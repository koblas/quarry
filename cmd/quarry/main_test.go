// Tests for the command line live in package main, since runProcess and the factories are unexported.
// run is the test wiring: runProcess's command line over testEnv, whose sync never reaches the network.
package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"testing"
	"time"

	"github.com/koblas/quarry/internal/cli"
	"github.com/koblas/quarry/internal/platform/money"
	"github.com/koblas/quarry/internal/store"
	"github.com/koblas/quarry/internal/store/duckstore"
)

// fakeRatesText is the Rates line's text after a sync over the one rate testEnv's source returns.
const fakeRatesText = "USD/CAD 2026-01-02 to 2026-01-02 (1 new)"

// fixedRates is the store option that fetches one fixed rate in place of the Bank of Canada; a test building its own
// newServerFactory passes it, or another WithRates, so no sync reaches the network.
func fixedRates() duckstore.Option {
	rate := store.Rate{Date: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), USDCAD: money.Rate(1_250_000), Series: "FXUSDCAD"}
	return duckstore.WithRates(fakeRates{rates: []store.Rate{rate}})
}

// errNoChildren is what testEnv's RunTool returns: no test may start a child process.
var errNoChildren = errors.New("test wiring starts no child process")

// testHome is testEnv's home directory: absolute and absent, so no test reaches a real Claude Desktop folder.
const testHome = "/quarry-test-home-that-does-not-exist"

// testQuarryBinary is the path testEnv reports for the running quarry, outside $TMPDIR.
const testQuarryBinary = "/opt/quarry-test/bin/quarry"

// errHomeUnset is what homeAt("") fails with: os.UserHomeDir's error when $HOME is unset.
var errHomeUnset = errors.New("$HOME is not defined")

// homeAt is the homeLookup that always finds home, or fails as os.UserHomeDir does with $HOME unset
// when home is "". A test passing it to the wiring needs no t.Setenv, so it can run in parallel.
func homeAt(home string) homeLookup {
	return func() (string, error) {
		if home == "" {
			return "", errHomeUnset
		}
		return home, nil
	}
}

// newTestHome is a fresh temporary home directory for a test to pass to testEnvIn and the *In helpers.
func newTestHome(tb testing.TB) string {
	tb.Helper()
	return tb.TempDir()
}

// testEnv is testEnvWith over the process's own $HOME. It is for the tests that must stay serial;
// every other test uses testEnvIn.
func testEnv(stdout, stderr io.Writer) cli.Env {
	return testEnvWith(os.UserHomeDir, stdout, stderr)
}

// testEnvIn is the test wiring over home ("" for an unset $HOME): testEnvWith(homeAt(home)).
func testEnvIn(home string, stdout, stderr io.Writer) cli.Env {
	return testEnvWith(homeAt(home), stdout, stderr)
}

// testEnvWith is the process wiring over lookup, with its sync fetching through fixedRates and no
// way to find or start a child.
func testEnvWith(lookup homeLookup, stdout, stderr io.Writer) cli.Env {
	info, _ := debug.ReadBuildInfo()
	env := envFor(info, lookup, stdout, stderr)
	env.NewServer = newServerFactory(env.BuildInfo, lookup, fixedRates())
	env.RunTool = func(context.Context, string, ...string) ([]byte, []byte, int, error) {
		return nil, nil, -1, errNoChildren
	}
	env.LookPath = func(file string) (string, error) { return "", &exec.Error{Name: file, Err: exec.ErrNotFound} }
	env.Home = testHome
	env.Executable = func() (string, error) { return testQuarryBinary, nil }
	return env
}

// run is the command line over testEnv: what runProcess is over the real wiring.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runWith(ctx, args, testEnv(stdout, stderr))
}

// runIn is run over testEnvIn(home).
func runIn(ctx context.Context, home string, args []string, stdout, stderr io.Writer) int {
	return runWith(ctx, args, testEnvIn(home, stdout, stderr))
}
