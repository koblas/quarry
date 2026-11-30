// run is unexported, so its tests live in package main rather than
// importing main from outside.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/koblas/quarry/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countFilesWithSuffix is how many entries in dir end in suffix.
func countFilesWithSuffix(t *testing.T, dir, suffix string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	count := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) {
			count++
		}
	}
	return count
}

const (
	configShown = "~/Library/Application Support/quarry/config.toml"
	configFix   = "; fix the file and run the command again"

	combinedCarryWarning = "cannot carry import history, findings or exchange rates forward from the previous store (the file is not a DuckDB database); " +
		"all three start again with this sync"

	dropSkippedWarning = "cannot compare this import with the previous store (the file is not a DuckDB database); the drop check was skipped"
)

// badConfigValue is a config file one value of which a command refuses, and the refusal's line before the fix hint.
type badConfigValue struct{ name, content, line string }

// quickenAndReportingBadValues are the refused quicken.path and reporting.currency values every config-reading
// command refuses the same way.
func quickenAndReportingBadValues() []badConfigValue {
	return []badConfigValue{
		{
			name: "quicken.path not a string", content: "quicken.path = 12\n",
			line: configShown + ": quicken.path must be a path in quotes, got 12",
		},
		{
			name: "quicken.path relative", content: "quicken.path = \"Home.quicken\"\n",
			line: configShown + ": quicken.path must be a full path or start with ~/, got \"Home.quicken\"",
		},
		{
			name: "reporting.currency another currency", content: "reporting.currency = \"EUR\"\n",
			line: configShown + ": reporting.currency must be CAD, USD or native, got \"EUR\"",
		},
	}
}

// corruptPreviousStore syncs once, then replaces the store with bytes DuckDB cannot open.
func corruptPreviousStore(t *testing.T, home string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	require.Equal(t, 0, runIn(context.Background(), home, []string{"sync"}, &stdout, &stderr), stderr.String())
	require.NoError(t, os.WriteFile(storePathUnder(home), []byte("this is not a database"), 0o600))
}

// configPath is the config file's absolute path under home, as --json names it.
func configPath(home string) string { return filepath.Join(storeDirUnder(home), "config.toml") }

// writeConfig writes content as the config file under home.
func writeConfig(t *testing.T, home, content string) {
	t.Helper()
	dir := storeDirUnder(home)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(content), 0o600))
}

// fileDigest is the hex SHA-256 of the file at path.
func fileDigest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func Test_run_sync_refuses_a_malformed_config_before_taking_a_snapshot(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeStatusFixtureBundle(t, home)
	quarryDir := storeDirUnder(home)
	snapshotsDir := filepath.Join(quarryDir, "snapshots")
	var goodStdout, goodStderr bytes.Buffer
	require.Equal(t, 0, runIn(context.Background(), home, []string{"sync"}, &goodStdout, &goodStderr), goodStderr.String())
	storeBefore := fileDigest(t, filepath.Join(quarryDir, "quarry.duckdb"))
	require.NoError(t, os.WriteFile(filepath.Join(quarryDir, "config.toml"), []byte("[snapshots\nkeep = 24\n"), 0o600))

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync"})

	assert.Equal(t, 1, countFilesWithSuffix(t, snapshotsDir, ".sqlite"))
	assert.Equal(t, storeBefore, fileDigest(t, filepath.Join(quarryDir, "quarry.duckdb")))
	require.Equal(t, 1, exitCode, stderr.String())
	assert.Empty(t, stdout.String())
	assert.Regexp(t, "^"+regexp.QuoteMeta("quarry: cannot read ~/Library/Application Support/quarry/config.toml: line 1: ")+
		"[^\n]+"+regexp.QuoteMeta("; fix the file and run the command again")+"\n$", stderr.String())
}

func Test_run_sync_refuses_a_relative_quicken_path(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args func(bundleDir string) []string
	}{
		{name: "bare sync", args: func(string) []string { return []string{"sync"} }},
		{name: "with --quicken, which does not excuse the key", args: func(bundleDir string) []string { return []string{"sync", "--quicken", bundleDir} }},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := newTestHome(t)
			bundle := writeStatusFixtureBundle(t, home)
			writeConfig(t, home, "quicken.path = \"Home.quicken\"\n")

			exitCode, stdout, stderr := runCaptureIn(context.Background(), home, c.args(bundle.Dir))

			assert.Empty(t, stdout.String())
			assert.Equal(t, "quarry: "+configShown+": quicken.path must be a full path or start with ~/, got \"Home.quicken\""+configFix+"\n", stderr.String())
			assert.Equal(t, 1, exitCode)
		})
	}
}

func Test_run_sync_refuses_a_quicken_path_that_is_not_a_string(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args []string
	}{
		{name: "bare sync", args: []string{"sync"}},
		{name: "with --from, which never reads Quicken", args: []string{"sync", "--from", "20260927T143005Z"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := newTestHome(t)
			writeConfig(t, home, "quicken.path = 12\n")

			exitCode, stdout, stderr := runCaptureIn(context.Background(), home, c.args)

			assert.Empty(t, stdout.String())
			assert.Equal(t, "quarry: "+configShown+": quicken.path must be a path in quotes, got 12"+configFix+"\n", stderr.String())
			assert.Equal(t, 1, exitCode)
		})
	}
}

func Test_run_sync_refuses_a_bad_config_value_with_the_ruled_copy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		content string
		line    string
	}{
		{
			name: "snapshots.keep of zero", content: "snapshots.keep = 0\n",
			line: configShown + ": snapshots.keep must be a whole number of 1 or more, got 0",
		},
		{
			name: "snapshots.keep as a string", content: "snapshots.keep = \"twelve\"\n",
			line: configShown + ": snapshots.keep must be a whole number of 1 or more, got \"twelve\"",
		},
		{
			name: "snapshots.keep as a table", content: "[snapshots.keep]\nx = 1\n",
			line: configShown + ": snapshots.keep must be a whole number of 1 or more, got a table",
		},
		{
			name: "snapshots.keep over several lines", content: "snapshots.keep = [ 1,\n  2 ]\n",
			line: configShown + ": snapshots.keep must be a whole number of 1 or more, got [ 1, 2 ]",
		},
		{
			name: "quicken.path as a table", content: "[quicken.path]\nx = 1\n",
			line: configShown + ": quicken.path must be a path in quotes, got a table",
		},
		{
			name: "snapshots as a plain value", content: "snapshots = 3\n",
			line: configShown + ": snapshots must be a table, such as snapshots.keep = 12, got 3",
		},
		{
			name: "quicken as a plain value", content: "quicken = \"x\"\n",
			line: configShown + ": quicken must be a table, such as quicken.path = \"~/Documents/Home.quicken\", got \"x\"",
		},
		{
			name: "reporting.currency another currency", content: "reporting.currency = \"EUR\"\n",
			line: configShown + ": reporting.currency must be CAD, USD or native, got \"EUR\"",
		},
		{
			name: "reporting as a plain value", content: "reporting = \"CAD\"\n",
			line: configShown + ": reporting must be a table, such as reporting.currency = \"CAD\", got \"CAD\"",
		},
		{
			name: "an adjustment without a date", content: "[[acb.adjustment]]\nsecurity = \"sec-41\"\nreturn-of-capital = 12.34\n",
			line: configShown + ": acb.adjustment item 1 needs date, such as date = 2024-12-31",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := newTestHome(t)
			writeConfig(t, home, c.content)

			exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync"})

			assert.Empty(t, stdout.String())
			assert.Equal(t, "quarry: "+c.line+configFix+"\n", stderr.String())
			assert.Equal(t, 1, exitCode)
		})
	}
}

func Test_run_refuses_an_account_number_in_an_accounts_list_masked(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeConfig(t, home, "[accounts]\nregistered = [12345678]\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync"})

	assert.Empty(t, stdout.String())
	assert.Equal(t, "quarry: "+configShown+": accounts.registered must hold only account ids in quotes, got ****5678 as item 1"+configFix+"\n", stderr.String())
	assert.Equal(t, 1, exitCode)
}

func Test_run_sync_refuses_a_config_it_cannot_read(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	require.NoError(t, os.MkdirAll(filepath.Join(storeDirUnder(home), "config.toml"), 0o700))

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync"})

	assert.Empty(t, stdout.String())
	assert.Equal(t, "quarry: cannot read "+configShown+": is a directory"+configFix+"\n", stderr.String())
	assert.Equal(t, 1, exitCode)
}

// readCommandArgs is one invocation of each read command over the store malformedConfigFixture builds.
func readCommandArgs() map[string][]string {
	return map[string][]string{
		"accounts":  {"accounts"},
		"holdings":  {"holdings"},
		"networth":  {"networth"},
		"acb":       {"acb"},
		"anomalies": {"anomalies", "--since", "2026-01", "--until", "2026-09"},
		"spend":     {"spend", "--since", "2026-01", "--until", "2026-09"},
		"cashflow":  {"cashflow", "--since", "2026-01", "--until", "2026-09"},
		"recurring": {"recurring", "--since", "2026-01", "--until", "2026-09"},
	}
}

// currencyIgnored are the read commands that load the config even when given --currency.
var currencyIgnored = map[string]bool{"accounts": true, "acb": true}

// currencyHonouringCommands are the readCommandArgs commands, in name order, that skip the config when
// given --currency: every one except currencyIgnored.
func currencyHonouringCommands() []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(readCommandArgs())) {
		if !currencyIgnored[name] {
			names = append(names, name)
		}
	}

	return names
}

// readCommandFixture builds a store every readCommandArgs invocation reads, with no config file;
// it returns the home and each invocation's output, except acb's.
func readCommandFixture(t *testing.T) (string, map[string]string) {
	t.Helper()
	home := newTestHome(t)
	rows := cashFlowRows(
		[]store.Account{chequingAccount("acct-chq", 1), brokerageAccount("acct-cad", 2, "CAD")},
		spendSplit{id: "s01", account: "acct-chq", category: "cat-salary", currency: "CAD", day: day(2026, 3, 1), cents: 50000},
		spendSplit{id: "s02", account: "acct-chq", category: "cat-groceries", currency: "CAD", day: day(2026, 3, 10), cents: -12000},
		spendSplit{id: "s03", account: "acct-chq", category: "cat-groceries", payee: "payee-costco", currency: "CAD", day: day(2026, 7, 5), cents: -2000},
		spendSplit{id: "s04", account: "acct-chq", category: "cat-groceries", payee: "payee-costco", currency: "CAD", day: day(2026, 8, 5), cents: -2000},
		spendSplit{id: "s05", account: "acct-chq", category: "cat-groceries", payee: "payee-costco", currency: "CAD", day: day(2026, 9, 5), cents: -2000},
		spendSplit{id: "s06", account: "acct-chq", category: "cat-groceries", payee: "payee-bakery", currency: "CAD", day: day(2026, 3, 1), cents: -10000},
		spendSplit{id: "s07", account: "acct-chq", category: "cat-groceries", payee: "payee-bakery", currency: "CAD", day: day(2026, 4, 1), cents: -10000},
		spendSplit{id: "s08", account: "acct-chq", category: "cat-groceries", payee: "payee-bakery", currency: "CAD", day: day(2026, 5, 1), cents: -10000},
		spendSplit{id: "s09", account: "acct-chq", category: "cat-groceries", payee: "payee-bakery", currency: "CAD", day: day(2026, 6, 1), cents: -25000},
	)
	rows.Securities = []store.Security{{ID: "sec-acme", SourceID: 1, Name: "Acme Corp", Ticker: new("ACME"), Currency: new("CAD")}}
	rows.InvestmentTransactions = []store.InvestmentTransaction{holdingsBuy("inv-acme", 1, "acct-cad", "sec-acme", "CAD", 1_000_000)}
	rows.Prices = []store.Price{{SecurityID: "sec-acme", SourceID: 1, Date: holdingsDay(9), Price: 31_420_000}}
	replaceStore(t, home, rows)
	before := map[string]string{}
	for name, args := range readCommandArgs() {
		// With no config, acb refuses acct-cad as unclassified; no test reads its output from before.
		if name == "acb" {
			continue
		}
		var stdout, stderr bytes.Buffer
		require.Equal(t, 0, runWith(context.Background(), args, spendEnvIn(home, &stdout, &stderr)), stderr.String())
		before[name] = stdout.String()
	}
	require.Contains(t, before["anomalies"], "Bakery")

	return home, before
}

// malformedConfigFixture is readCommandFixture followed by a config file that is not valid TOML;
// it returns the home and each invocation's output from before the file was written.
func malformedConfigFixture(t *testing.T) (string, map[string]string) {
	t.Helper()
	home, before := readCommandFixture(t)
	writeConfig(t, home, "[snapshots\nkeep = 24\n")

	return home, before
}

func Test_run_read_commands_refuse_a_malformed_config(t *testing.T) {
	t.Parallel()
	home, _ := malformedConfigFixture(t)

	for name, args := range readCommandArgs() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, args)

			assert.Equal(t, 1, exitCode)
			assert.Empty(t, stdout.String())
			assert.Regexp(t, "^"+regexp.QuoteMeta("quarry: cannot read "+configShown+": line 1: ")+"[^\n]+"+regexp.QuoteMeta(configFix)+"\n$", stderr.String())
		})
	}
}

func Test_run_read_commands_refuse_a_masked_account_list(t *testing.T) {
	t.Parallel()
	home, _ := readCommandFixture(t)
	writeConfig(t, home, "[accounts]\nregistered = [12345678]\n")

	for name, args := range readCommandArgs() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, args)

			assert.Equal(t, 1, exitCode)
			assert.Empty(t, stdout.String())
			assert.Equal(t, "quarry: "+configShown+": accounts.registered must hold only account ids in quotes, got ****5678 as item 1"+configFix+"\n", stderr.String())
		})
	}
}

func Test_run_read_commands_refuse_a_bad_acb_adjustment(t *testing.T) {
	t.Parallel()
	home, _ := readCommandFixture(t)
	const item = "[[acb.adjustment]]\nsecurity = \"sec-41\"\ndate = 2024-12-31\nreturn-of-capital = "
	const amountMust = ": acb.adjustment item 2: return-of-capital must be an amount in CAD above 0 with at most two decimals, such as 12.34, got "
	writeConfig(t, home, item+"12.34\n\n"+item+"12.345\n")

	for name, args := range readCommandArgs() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, args)

			assert.Equal(t, 1, exitCode)
			assert.Empty(t, stdout.String())
			assert.Equal(t, "quarry: "+configShown+amountMust+"12.345"+configFix+"\n", stderr.String())
		})
	}
}

func Test_run_read_commands_ignore_a_malformed_config_when_given_a_currency(t *testing.T) {
	t.Parallel()
	home, before := malformedConfigFixture(t)
	args := readCommandArgs()
	names := currencyHonouringCommands()
	require.NotEmpty(t, names)

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, append(args[name], "--currency", "CAD"))

			assert.Equal(t, before[name], stdout.String())
			assert.Empty(t, stderr.String())
			assert.Equal(t, 0, exitCode)
		})
	}
}

func Test_run_accounts_and_acb_refuse_a_malformed_config_even_when_given_a_currency(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"accounts", "acb"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			home, _ := malformedConfigFixture(t)

			exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, []string{command, "--currency", "CAD"})

			assert.Equal(t, 1, exitCode)
			assert.Empty(t, stdout.String())
			assert.Regexp(t, "^"+regexp.QuoteMeta("quarry: cannot read "+configShown+": line 1: ")+"[^\n]+"+regexp.QuoteMeta(configFix)+"\n$", stderr.String())
		})
	}
}

func Test_run_sql_ignores_a_malformed_config(t *testing.T) {
	t.Parallel()
	home, _ := malformedConfigFixture(t)

	exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, []string{"sql", "SELECT name FROM accounts"})

	assert.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), "Chequing")
	assert.Empty(t, stderr.String())
}

func Test_run_search_ignores_a_malformed_config(t *testing.T) {
	t.Parallel()
	home, _ := malformedConfigFixture(t)

	exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, []string{"search"})

	assert.Equal(t, 0, exitCode, stderr.String())
	assert.Contains(t, stdout.String(), "Costco")
	assert.Empty(t, stderr.String())
}

func Test_run_mcp_search_transactions_ignores_a_malformed_config(t *testing.T) {
	t.Parallel()
	home, _ := malformedConfigFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), mcpTestDeadline)
	defer cancel()
	peer := startClockedMCP(ctx, t, home)

	result, err := peer.session.CallTool(ctx, &sdk.CallToolParams{Name: "search_transactions", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.NoError(t, peer.session.Close())
	peer.waitForExit(ctx, t)

	require.False(t, result.IsError, textOf(result))
	doc := decodeSearchJSON(t, textOf(result))
	assert.Contains(t, textOf(result), "Costco")
	assert.Equal(t, []string{}, doc.Warnings)
	assert.Empty(t, peer.stderr.String())
}

func Test_run_spend_refuses_a_bad_flag_before_reading_a_malformed_config(t *testing.T) {
	t.Parallel()
	home, _ := malformedConfigFixture(t)

	exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, []string{"spend", "--since", "bogus"})

	assert.Equal(t, 2, exitCode)
	assert.Empty(t, stdout.String())
	assert.Equal(t, "quarry: --since \"bogus\" is not a date; use YYYY, YYYY-MM or YYYY-MM-DD\n", stderr.String())
}

func Test_run_findings_refuses_a_bad_config_before_looking_for_a_store(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeConfig(t, home, "snapshots.keep = 0\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"findings"})

	assert.Equal(t, 1, exitCode)
	assert.Empty(t, stdout.String())
	assert.Equal(t, "quarry: "+configShown+": snapshots.keep must be a whole number of 1 or more, got 0"+configFix+"\n", stderr.String())
}

func Test_run_findings_refuses_a_bad_reporting_currency_before_looking_for_a_store(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeConfig(t, home, "reporting.currency = \"EUR\"\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"findings"})

	assert.Equal(t, 1, exitCode)
	assert.Empty(t, stdout.String())
	assert.Equal(t, "quarry: "+configShown+": reporting.currency must be CAD, USD or native, got \"EUR\""+configFix+"\n", stderr.String())
}

func Test_run_findings_lists_after_warning_about_an_unknown_config_key(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	replaceStore(t, home, spendRows([]store.Account{chequingAccount("acct-1", 1)},
		spendSplit{id: "1", account: "acct-1", category: "cat-fuel", payee: "payee-costco", currency: "CAD", day: day(2026, 9, 1), cents: -4500}))
	writeConfig(t, home, "snapshot.keep = 3\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"findings"})

	assert.Equal(t, 0, exitCode)
	assert.Equal(t, "No open findings\n", stdout.String())
	assert.Equal(t, "quarry: warning: "+configShown+": unknown key snapshot.keep; quarry ignores it\n", stderr.String())
}

func Test_run_sync_warns_about_unknown_config_keys_before_its_own_warnings(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeStatusFixtureBundle(t, home)
	corruptPreviousStore(t, home)
	writeConfig(t, home, "snapshot.keep = 3\n")

	exitCode, _, stderr := runCaptureIn(context.Background(), home, []string{"sync"})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Equal(t, "quarry: warning: "+configShown+": unknown key snapshot.keep; quarry ignores it\n"+
		"quarry: warning: "+combinedCarryWarning+"\n"+
		"quarry: warning: "+dropSkippedWarning+"\n",
		stderr.String())
}

func Test_run_sync_warns_about_a_config_key_that_differs_from_a_known_one_only_in_letter_case(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeStatusFixtureBundle(t, home)
	corruptPreviousStore(t, home)
	writeConfig(t, home, "[Snapshots]\nKeep = 50\n")

	exitCode, _, stderr := runCaptureIn(context.Background(), home, []string{"sync"})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Equal(t, "quarry: warning: "+configShown+": unknown key Snapshots; quarry ignores it\n"+
		"quarry: warning: "+combinedCarryWarning+"\n"+
		"quarry: warning: "+dropSkippedWarning+"\n",
		stderr.String())
}

func Test_run_sync_json_lists_config_warnings_before_its_own_without_the_prefix(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeStatusFixtureBundle(t, home)
	corruptPreviousStore(t, home)
	writeConfig(t, home, "snapshot.keep = 3\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--json"})

	require.Equal(t, 0, exitCode, stderr.String())
	var doc struct {
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &doc))
	assert.Equal(t, []string{
		configPath(home) + ": unknown key snapshot.keep; quarry ignores it",
		combinedCarryWarning,
		dropSkippedWarning,
	}, doc.Warnings)
}

func Test_run_sync_json_lists_the_history_warning_after_the_config_warning_without_the_prefix(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeStatusFixtureBundle(t, home)
	corruptPreviousStore(t, home)
	writeConfig(t, home, "snapshot.keep = 3\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--json"})

	require.Equal(t, 0, exitCode, stderr.String())
	var doc struct {
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &doc))
	assert.Equal(t, []string{
		configPath(home) + ": unknown key snapshot.keep; quarry ignores it",
		combinedCarryWarning,
		dropSkippedWarning,
	}, doc.Warnings)
}

func Test_run_sync_quotes_an_unknown_config_key_that_is_not_a_bare_key(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeStatusFixtureBundle(t, home)
	corruptPreviousStore(t, home)
	writeConfig(t, home, "\"snapshots.keep\" = 5\n")

	exitCode, _, stderr := runCaptureIn(context.Background(), home, []string{"sync"})

	require.Equal(t, 0, exitCode, stderr.String())
	assert.Equal(t, "quarry: warning: "+configShown+": unknown key \"snapshots.keep\"; quarry ignores it\n"+
		"quarry: warning: "+combinedCarryWarning+"\n"+
		"quarry: warning: "+dropSkippedWarning+"\n",
		stderr.String())
}

func Test_run_sync_json_lists_a_quoted_unknown_config_key_without_the_prefix(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	writeStatusFixtureBundle(t, home)
	corruptPreviousStore(t, home)
	writeConfig(t, home, "\"a\\nb\" = 1\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--json"})

	require.Equal(t, 0, exitCode, stderr.String())
	var doc struct {
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &doc))
	assert.Equal(t, []string{
		configPath(home) + ": unknown key \"a\\nb\"; quarry ignores it",
		combinedCarryWarning,
		dropSkippedWarning,
	}, doc.Warnings)
}

func Test_run_sync_from_json_names_the_config_file_by_its_absolute_path_and_stderr_abbreviates_it(t *testing.T) {
	t.Parallel()
	home := newTestHome(t)
	syncBundleIn(t, home, writeNamedAccountBundle(t, filepath.Join(home, "Documents"), "Chequing"))
	manifest := onlyFileWithSuffix(t, filepath.Join(storeDirUnder(home), "snapshots"), ".json")
	writeConfig(t, home, "snapshot.keep = 3\n")

	exitCode, stdout, stderr := runCaptureIn(context.Background(), home, []string{"sync", "--from", strings.TrimSuffix(filepath.Base(manifest), ".json"), "--json"})

	require.Equal(t, 0, exitCode, stderr.String())
	var doc struct {
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &doc))
	assert.Equal(t, []string{configPath(home) + ": unknown key snapshot.keep; quarry ignores it"}, doc.Warnings)
	assert.Equal(t, "quarry: warning: "+configShown+": unknown key snapshot.keep; quarry ignores it\n", stderr.String())
}

func Test_run_spend_warns_about_an_unknown_config_key_and_json_names_it_absolutely(t *testing.T) {
	t.Parallel()
	t.Run("text", func(t *testing.T) {
		t.Parallel()
		home, _ := readCommandFixture(t)
		writeConfig(t, home, "snapshot.keep = 3\n")

		exitCode, _, stderr := runSpendCaptureIn(context.Background(), home, readCommandArgs()["spend"])

		require.Equal(t, 0, exitCode, stderr.String())
		assert.Equal(t, "quarry: warning: "+configShown+": unknown key snapshot.keep; quarry ignores it\n", stderr.String())
	})
	t.Run("json", func(t *testing.T) {
		t.Parallel()
		home, _ := readCommandFixture(t)
		writeConfig(t, home, "snapshot.keep = 3\n")

		exitCode, stdout, stderr := runSpendCaptureIn(context.Background(), home, append(readCommandArgs()["spend"], "--json"))

		require.Equal(t, 0, exitCode, stderr.String())
		var doc struct {
			Warnings []string `json:"warnings"`
		}
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &doc))
		assert.Equal(t, []string{configPath(home) + ": unknown key snapshot.keep; quarry ignores it"}, doc.Warnings)
		assert.Equal(t, "quarry: warning: "+configShown+": unknown key snapshot.keep; quarry ignores it\n", stderr.String())
	})
}
