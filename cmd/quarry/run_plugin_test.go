// Package main: main cannot be imported, so these tests live beside the unexported run and
// the test helpers the cmd/quarry tests share.
package main

import (
	"encoding/json"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const wantMarketplaceJSON = `{
  "name": "quarry",
  "owner": { "name": "David Koblas" },
  "description": "quarry: answer questions from your Quicken Classic for Mac data",
  "plugins": [
    { "name": "quarry", "source": "./plugin", "description": "Skill and MCP server config for quarry, which reads your Quicken Classic for Mac data" }
  ]
}
`

// wantPluginJSON is plugin.json as release-please writes it: its json extra-file updater
// re-serializes the file with a two-space indent and sets "version" to the released one, which
// .release-please-manifest.json records.
func wantPluginJSON(t *testing.T) string {
	t.Helper()
	var manifest map[string]string
	require.NoError(t, json.Unmarshal([]byte(repoFile(t, ".release-please-manifest.json")), &manifest))
	require.NotEmpty(t, manifest["."], "release-please manifest version")
	return `{
  "name": "quarry",
  "description": "Answer questions about your money from your Quicken Classic for Mac data with quarry. Requires the quarry binary on your PATH.",
  "version": "` + manifest["."] + `",
  "author": {
    "name": "David Koblas"
  },
  "mcpServers": {
    "quarry": {
      "command": "quarry",
      "args": [
        "mcp"
      ]
    }
  }
}
`
}

func Test_plugin_manifests_list_quarry_and_start_its_mcp_server(t *testing.T) {
	t.Parallel()
	marketplace := repoFile(t, ".claude-plugin/marketplace.json")
	plugin := repoFile(t, "plugin/.claude-plugin/plugin.json")

	assert.Equal(t, wantMarketplaceJSON, marketplace) //nolint:testifylint // byte-equal is the contract, not JSON-equivalence
	assert.Equal(t, wantPluginJSON(t), plugin)
	assert.NoFileExists(t, repoRoot+"plugin/.mcp.json")
}

func Test_plugin_manifests_agree_on_where_the_plugin_lives_and_how_it_starts_quarry(t *testing.T) {
	t.Parallel()
	var marketplace struct {
		Plugins []struct {
			Name   string `json:"name"`
			Source string `json:"source"`
		} `json:"plugins"`
	}
	require.NoError(t, json.Unmarshal([]byte(repoFile(t, ".claude-plugin/marketplace.json")), &marketplace))
	var plugin struct {
		Name       string `json:"name"`
		McpServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal([]byte(repoFile(t, "plugin/.claude-plugin/plugin.json")), &plugin))

	require.Len(t, marketplace.Plugins, 1)
	listed := marketplace.Plugins[0]
	assert.True(t, strings.HasPrefix(listed.Source, "./"), "marketplace source %q", listed.Source)
	assert.FileExists(t, path.Join(repoRoot, listed.Source, ".claude-plugin/plugin.json"))
	assert.Equal(t, listed.Name, plugin.Name)
	assert.Equal(t, "quarry", plugin.McpServers["quarry"].Command)
	assert.Equal(t, []string{"mcp"}, plugin.McpServers["quarry"].Args)
}

func Test_notices_and_prd_carry_the_ruled_plugin_edits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		file string
		want string
	}{
		{
			"notices credit the plugin for the skill layout and rules",
			"THIRD_PARTY_NOTICES",
			"plugin/ (skill layout and the untrusted-data and reporting rules in SKILL.md)",
		},
		{
			"prd lists the shipped references and defers the Phase 4 ones",
			"docs/product/components.md",
			"`spending.md`, `cash-flow.md`, `recurring-and-anomalies.md`, `search.md`, `findings.md` " +
				"(walking David through the findings worklist) and `monthly-summary.md` (the launchd job " +
				"that runs sync and summary each month), with `.sql` recipes where no command answers " +
				"the question; `net-worth.md` and `investments.md` arrive with Phase 4.",
		},
		{
			"prd limits the generated schema reference to tables, views and conventions",
			"docs/product/components.md",
			"(generated from the store, so it can't drift; it lists tables, views and conventions only, " +
				"never accounts or categories)",
		},
		{
			"prd places the plugin manifest and the marketplace listing",
			"docs/product/components.md",
			"bundles the skill and the MCP server config (in `plugin.json`), in `plugin/`, " +
				"listed by `.claude-plugin/marketplace.json` at the repo root",
		},
		{
			"prd records that the category tax line is not imported",
			"docs/product/milestones-risks.md",
			"Quicken's category tax line is not imported; tax totals are by user-named category until it is.",
		},
		{
			"prd notes the securities type and currency conventions",
			"docs/product/architecture.md",
			"(type deferred: Quicken's type codes are unlabelled; currency as recorded, NULL when Quicken has none)",
		},
		{
			"prd names v_holdings as built from holding_shares",
			"docs/product/architecture.md",
			"`v_holdings` (shares and value by day, from `holding_shares`; Phase 4b)",
		},
		{
			"prd lists the holdings command beside accounts",
			"docs/product/components.md",
			"| `quarry accounts` | Accounts with current balances, closed ones on request | " +
				"| `quarry holdings` | Securities held in each investment account on one day " +
				"(`--as-of`, default today) with share count, latest price and its date, and value; " +
				"`--account` to narrow, cash in investment accounts not included |",
		},
		{
			"prd lists the holdings MCP tool beside search_transactions",
			"docs/product/components.md",
			"transfers and report-excluded transactions included and flagged | " +
				"| `holdings` | Securities held on one day (as_of, default today) with share count, " +
				"latest price and its date, and value, with accounts and currency parameters; " +
				"cash in investment accounts not included |",
		},
		{
			"prd describes the Claude install on both targets",
			"docs/product/decisions.md",
			"- Claude install: quarry claude install / uninstall act on Claude Code and Claude Desktop, " +
				"whichever is on the Mac. Claude Code gets the plugin by running the claude command (user scope); " +
				"quarry never edits Claude Code's files, and the download is Claude Code's, not quarry's. " +
				"Claude Desktop gets only the MCP server, as the mcpServers.quarry entry in its config file " +
				"with quarry's full path; quarry changes only that entry, keeps a backup of the file it replaces, " +
				"and refuses a file it cannot parse or an entry it does not own.",
		},
		{
			"prd security bullet limits the Claude Desktop change to the quarry entry",
			"docs/product/security-privacy.md",
			"- **Claude Desktop config.** quarry claude install and uninstall change only the quarry entry " +
				"in Claude Desktop's config file, never another key, and save the file they replace beside it.",
		},
		{
			"prd names the investment transactions table and its cash side in transactions",
			"docs/product/architecture.md",
			"| `investment_transactions` (commission DECIMAL(18,4)) | Action (buy, sell, dividend, reinvest, share transfer, split), security, shares, price, fees, amount " +
				"| Cash side also appears in `transactions` |",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Contains(t, collapseWhitespace(repoFile(t, tt.file)), tt.want)
		})
	}
}

// collapseWhitespace joins wrapped lines so a pinned sentence matches wherever
// the file breaks it.
func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

const (
	readmeClaudeCodeHeading = "## Use quarry with Claude Code or Claude Desktop"
	readmeInstallHeading    = "## Install or remove quarry"
	readmeMonthlyHeading    = "## Run a monthly summary"
	readmeCreditsHeading    = "## Credits"
)

func Test_readme_section_for_claude_code_is_verbatim_and_precedes_credits(t *testing.T) {
	t.Parallel()
	readme := repoFile(t, "README.md")

	section := readmeSection(t, readmeClaudeCodeHeading)

	assert.Equal(t, ticks(readmeClaudeCodeSection), section)
	assert.Less(t, strings.Index(readme, readmeClaudeCodeHeading), strings.Index(readme, "\n"+readmeCreditsHeading+"\n"))
}

func Test_readme_section_for_installing_and_removing_the_plugin_is_verbatim(t *testing.T) {
	t.Parallel()
	readme := repoFile(t, "README.md")

	section := readmeSection(t, readmeInstallHeading)

	assert.Equal(t, ticks(readmeInstallSection), section)
	assert.Less(t, strings.Index(readme, readmeClaudeCodeHeading), strings.Index(readme, "\n"+readmeInstallHeading+"\n"))
	assert.Less(t, strings.Index(readme, "\n"+readmeInstallHeading+"\n"), strings.Index(readme, "\n"+readmeMonthlyHeading+"\n"))
	assert.Less(t, strings.Index(readme, "\n"+readmeMonthlyHeading+"\n"), strings.Index(readme, "\n"+readmeCreditsHeading+"\n"))
}

// readmeSection is README.md from heading to the end of that section, which the next `## ` heading closes.
func readmeSection(t *testing.T, heading string) string {
	t.Helper()
	readme := repoFile(t, "README.md")
	start := strings.Index(readme, heading+"\n")
	require.GreaterOrEqual(t, start, 0, "README.md must carry the %q section", heading)
	rest := readme[start:]
	end := strings.Index(rest[len(heading):], "\n## ")
	require.GreaterOrEqual(t, end, 0, "a section must follow the %q section", heading)
	return strings.TrimRight(rest[:len(heading)+end], "\n")
}

// Ruled copy: the README sections, byte for byte.
//
//nolint:lll // ruled copy is pinned byte-equal, so its lines cannot wrap
const (
	readmeClaudeCodeSection = `## Use quarry with Claude Code or Claude Desktop

quarry ships a Claude Code plugin: a skill that teaches Claude to answer questions from your Quicken data with quarry, and the config for quarry's MCP server. The plugin runs the ¤quarry¤ binary from your PATH, so install quarry first and check it works in a terminal. quarry links DuckDB through cgo, so it needs the Xcode Command Line Tools (¤xcode-select --install¤):

¤¤¤
go install github.com/koblas/quarry/cmd/quarry@latest
command -v quarry      # prints the path; if empty, add $(go env GOPATH)/bin to your PATH
quarry version         # prints the installed release, e.g. quarry v1.0.0
quarry status          # if there is no store yet, open your Quicken file and run: quarry sync
¤¤¤

Then add quarry to Claude Code and Claude Desktop, whichever you have:

¤¤¤
quarry claude install
¤¤¤

In Claude Code this runs ¤claude plugin marketplace add koblas/quarry¤ and ¤claude plugin install quarry@quarry¤ for you; you can run those two yourself instead. In Claude Desktop it adds quarry's MCP server; see below.

Ask Claude a question such as "How did our grocery spending change since 2022?" or "Which subscriptions started this year?", or type ¤/quarry:quarry¤ to load the skill yourself. Claude checks how fresh the data is with ¤quarry status¤, answers from quarry's output, and runs ¤quarry sync¤ only when you ask.

quarry's only network request is the exchange-rate fetch during ¤quarry sync¤, which carries nothing but dates, back to the date of your earliest transaction; ¤quarry claude install¤ has Claude Code download the plugin from GitHub, and quarry itself sends nothing. The output of the commands Claude runs becomes part of your conversation with Claude, so ask for totals rather than full transaction lists when that is all you need.

To update the plugin: ¤claude plugin marketplace update quarry¤. Update the quarry binary at the same time; if Claude reports that quarry is older than the skill, update quarry.`

	readmeInstallSection = `## Install or remove quarry

In Claude Code, ¤quarry claude install¤ runs two commands for you, skipping each one that is already done, so running it again is safe:

¤¤¤
claude plugin marketplace add --scope user koblas/quarry
claude plugin install --scope user quarry@quarry
¤¤¤

Restart Claude Code to load the plugin. ¤quarry claude uninstall¤ runs the reverse, and leaves your quarry store alone:

¤¤¤
claude plugin uninstall --scope user quarry@quarry
claude plugin marketplace remove --scope user quarry
¤¤¤

A copy of the plugin installed only for a project, or by your organization, stays; ¤quarry claude uninstall¤ names each one, and does not remove the quarry marketplace while any remains.

In Claude Desktop, ¤quarry claude install¤ adds quarry's MCP server, not the skill, as the ¤quarry¤ entry under ¤mcpServers¤ in ¤~/Library/Application Support/Claude/claude_desktop_config.json¤, with the full path to quarry; ¤quarry claude uninstall¤ removes that entry and nothing else. Every other setting stays as it was, and whenever either command changes the file it saves the file it replaces as ¤claude_desktop_config.json.before-quarry¤ beside it. Quit Claude Desktop before you run either command, since Desktop can rewrite that file while it runs, then reopen Desktop. If Claude Code or Claude Desktop is not on this Mac, both commands skip it and say so.

To add only the MCP server to Claude Code, without the skill, run:

¤¤¤
claude mcp add --scope user quarry -- quarry mcp
¤¤¤`
)
