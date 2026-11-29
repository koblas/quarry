package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/koblas/quarry/internal/cli"
	"github.com/koblas/quarry/internal/config"
	"github.com/koblas/quarry/internal/fx"
	"github.com/koblas/quarry/internal/importer"
	"github.com/koblas/quarry/internal/mcp"
	"github.com/koblas/quarry/internal/platform/lockfile"
	"github.com/koblas/quarry/internal/platform/toolrun"
	v9 "github.com/koblas/quarry/internal/quicken/v9"
	"github.com/koblas/quarry/internal/report"
	"github.com/koblas/quarry/internal/snapshot"
	"github.com/koblas/quarry/internal/store/duckstore"
	"github.com/koblas/quarry/internal/version"
)

// These guards document that the wired types satisfy each consumer's port with no adapter.
var (
	_ snapshot.Importer   = (*importer.Server)(nil)
	_ importer.Store      = (*duckstore.Store)(nil)
	_ snapshot.StoreProbe = (*duckstore.Store)(nil)
	_ snapshot.Locker     = (*lockfile.Locker)(nil)
	_ report.Store        = (*duckstore.Store)(nil)

	_ duckstore.RatesSource = (*fx.Server)(nil)
)

// signalContext wraps parent with SIGINT/SIGTERM handling: ctx.Done() closes
// on either signal, and a goroutine calls stop once it does, so a second
// signal falls through to the OS default instead of staying diverted.
func signalContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	return ctx, stop
}

// homeLookup finds the user's home directory: os.UserHomeDir in the process, a fixed
// directory in tests, so no test has to set $HOME and each can run in parallel.
type homeLookup func() (string, error)

// newServerFactory returns cli.Execute's ServerFactory: a Server over the
// home lookup finds, its store stamped with the version info resolves to.
func newServerFactory(info *debug.BuildInfo, lookup homeLookup, storeOpts ...duckstore.Option) cli.ServerFactory {
	return func(ctx context.Context, opts ...snapshot.Option) (*snapshot.Server, error) {
		home, err := resolveHome(lookup, "sync")
		if err != nil {
			return nil, err
		}

		ref, err := v9.Reference(ctx)
		if err != nil {
			return nil, snapshot.FailureOutcome(ctx, err)
		}

		storeDir := storeDirUnder(home)
		st := duckstore.New(storeDir, append([]duckstore.Option{
			duckstore.WithQuarryVersion(buildVersion(info)), duckstore.WithRates(fx.NewServer()),
		}, storeOpts...)...)
		srv := snapshot.NewServer(append([]snapshot.Option{
			snapshot.WithSnapshotDir(snapshotsDirUnder(home)),
			snapshot.WithReference(v9.ReferenceLabel, ref),
			snapshot.WithEntityResolver(v9.ResolveName),
			snapshot.WithHome(home),
			snapshot.WithImporter(importer.NewServer(importer.WithStore(st), importer.WithEntityResolver(v9.ResolveName))),
			snapshot.WithStoreProbe(st),
			snapshot.WithLocker(lockfile.New(lockPathUnder(storeDir), lockfile.ModeSync)),
		}, opts...)...)
		return srv, nil
	}
}

// buildVersion is the version string info resolves to, "(devel)" when info is
// nil or records no version.
func buildVersion(info *debug.BuildInfo) string {
	return version.Resolve(info).Version
}

// newReportFactory returns cli.Execute's ReportFactory: it resolves the home
// directory through lookup and builds a report.Server over the store there, passing
// storeOpts to it. It never creates the store or its directory.
func newReportFactory(lookup homeLookup, storeOpts ...duckstore.Option) cli.ReportFactory {
	return func(_ context.Context, command string) (*report.Server, error) {
		home, err := resolveHome(lookup, command)
		if err != nil {
			return nil, err
		}

		st := duckstore.New(storeDirUnder(home), storeOpts...)
		return report.NewServer(report.WithStore(st), report.WithHome(home)), nil
	}
}

// newSnapshotsFactory returns cli.Execute's SnapshotsFactory: a Server over the snapshots
// folder and the store's probe, with no importer, and a prune-mode Locker only prune acquires.
func newSnapshotsFactory(lookup homeLookup, storeOpts ...duckstore.Option) cli.SnapshotsFactory {
	return func(_ context.Context, command string) (*snapshot.Server, error) {
		home, err := resolveHome(lookup, command)
		if err != nil {
			return nil, err
		}

		storeDir := storeDirUnder(home)
		return snapshot.NewServer(
			snapshot.WithSnapshotDir(snapshotsDirUnder(home)),
			snapshot.WithHome(home),
			snapshot.WithStoreProbe(duckstore.New(storeDir, storeOpts...)),
			snapshot.WithLocker(lockfile.New(lockPathUnder(storeDir), lockfile.ModePrune)),
		), nil
	}
}

// newConfigLoader returns cli.Execute's ConfigLoader: it resolves the home
// directory through lookup and loads the config file in quarry's store directory.
func newConfigLoader(lookup homeLookup) cli.ConfigLoader {
	return func(command string) (config.Config, error) {
		home, err := resolveHome(lookup, command)
		if err != nil {
			return config.Config{}, err
		}

		return config.Load(home, filepath.Join(storeDirUnder(home), "config.toml"))
	}
}

// newMCPServe returns cli.Execute's MCPServeFunc: an MCP server reporting the module version,
// reading the store through newReportFactory, then opts. It refuses without calling ready when lookup
// finds no home ($HOME unset).
func newMCPServe(info *debug.BuildInfo, lookup homeLookup, opts ...mcp.Option) cli.MCPServeFunc {
	return func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, ready func()) error {
		if _, err := resolveHome(lookup, "mcp"); err != nil {
			return err
		}
		srv := mcp.NewServer(append([]mcp.Option{
			mcp.WithVersion(buildVersion(info)),
			mcp.WithReport(mcp.ReportFactory(newReportFactory(lookup))),
			mcp.WithConfig(mcp.ConfigLoader(newConfigLoader(lookup))),
		}, opts...)...)
		// A broken stdout must surface as EPIPE from the write, not kill the process.
		signal.Ignore(syscall.SIGPIPE)
		ready()
		return srv.Serve(ctx, stdin, stdout, stderr)
	}
}

// storeDirUnder is the directory holding quarry's store and snapshots.
func storeDirUnder(home string) string {
	return filepath.Join(home, "Library", "Application Support", "quarry")
}

// lockPathUnder is the writer lock's file in the store directory storeDir.
func lockPathUnder(storeDir string) string {
	return filepath.Join(storeDir, "quarry.lock")
}

// snapshotsDirUnder is the directory holding the snapshots quarry has taken.
func snapshotsDirUnder(home string) string {
	return filepath.Join(storeDirUnder(home), "snapshots")
}

// errNoHome is the home-directory refusal's lead; resolveHome appends what to do.
var errNoHome = errors.New("cannot find your home directory ($HOME is not set)")

// resolveHome returns the home directory lookup finds, or the refusal telling
// them to set HOME and run command again; os.UserHomeDir's own text varies
// by platform.
func resolveHome(lookup homeLookup, command string) (string, error) {
	home, err := lookup()
	if err != nil {
		return "", fmt.Errorf("%w; set HOME, then run quarry %s again", errNoHome, command)
	}
	return home, nil
}

// defaultEnv is the process's wiring: envFor this binary's build info, with the real rates source.
func defaultEnv(stdout, stderr io.Writer) cli.Env {
	info, _ := debug.ReadBuildInfo()
	return envFor(info, os.UserHomeDir, stdout, stderr)
}

// envFor is the wiring for a binary built as info (nil when unknown): the real stdin, the given output
// streams, and the factories over the store under the home lookup finds, whose sync appends storeOpts.
func envFor(info *debug.BuildInfo, lookup homeLookup, stdout, stderr io.Writer, storeOpts ...duckstore.Option) cli.Env {
	home, _ := lookup() // "" on error: claude's path then prints raw
	return cli.Env{
		Stdin:        os.Stdin,
		Stdout:       stdout,
		Stderr:       stderr,
		NewServer:    newServerFactory(info, lookup, storeOpts...),
		NewReport:    newReportFactory(lookup),
		NewSnapshots: newSnapshotsFactory(lookup),
		LoadConfig:   newConfigLoader(lookup),
		ServeMCP:     newMCPServe(info, lookup),
		RunTool:      toolrun.Run,
		LookPath:     exec.LookPath,
		Home:         home,
		Executable:   os.Executable,
		IsTerminal:   isTerminal,
		Now:          time.Now,
		BuildInfo:    info,
	}
}

// runProcess is the process entrypoint's testable body: it delegates to
// cli.Execute over the real wiring, returning the process exit code (0 success, 1 failure, 2 usage).
func runProcess(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runWith(ctx, args, defaultEnv(stdout, stderr))
}

// runWith is runProcess against an explicit Env.
func runWith(ctx context.Context, args []string, env cli.Env) int {
	return exitCode(cli.Execute(ctx, args, env), env.Stderr)
}

// exitCode is the process exit code for err (0 for nil, 2 for a usage error, else 1),
// printing err to stderr unless the command already reported it.
func exitCode(err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	if _, ok := errors.AsType[cli.ReportedError](err); ok {
		return 1
	}
	_, _ = fmt.Fprintf(stderr, "quarry: %s\n", err)

	if _, ok := errors.AsType[cli.UsageError](err); ok {
		return 2
	}
	return 1
}
