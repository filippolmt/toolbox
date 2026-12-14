package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/filippolmt/toolbox/internal/config"
)

const (
	agentTopologyLib    = "assets/bin/agent-topology-lib.sh"
	agentTopologySource = `. /usr/local/lib/toolbox/agent-topology-lib.sh`
)

func wireAgentTopologyForTest(t *testing.T, dir string, body []byte) []byte {
	t.Helper()
	lib, err := Assets.ReadFile(agentTopologyLib)
	if err != nil {
		t.Fatalf("read %s: %v", agentTopologyLib, err)
	}
	path := filepath.Join(dir, "agent-topology-lib.sh")
	if err := os.WriteFile(path, lib, 0o644); err != nil {
		t.Fatalf("write agent topology library: %v", err)
	}
	out := strings.ReplaceAll(string(body), agentTopologySource, `. "`+path+`"`)
	return []byte(wireWorktrunkMarkersForTest(t, dir, out))
}

// wireWorktrunkMarkersForTest points a script's source line for the Worktrunk
// markers library at a copy of the embedded one under dir.
func wireWorktrunkMarkersForTest(t *testing.T, dir, body string) string {
	t.Helper()
	lib, err := Assets.ReadFile("assets/bin/worktrunk-markers-lib.sh")
	if err != nil {
		t.Fatalf("read worktrunk markers library: %v", err)
	}
	path := filepath.Join(dir, "worktrunk-markers-lib.sh")
	if err := os.WriteFile(path, lib, 0o644); err != nil {
		t.Fatalf("write worktrunk markers library: %v", err)
	}
	return strings.ReplaceAll(body, ". /usr/local/lib/toolbox/worktrunk-markers-lib.sh", `. "`+path+`"`)
}

func runAgentTopology(t *testing.T, script string, env ...string) string {
	t.Helper()

	body, err := Assets.ReadFile(agentTopologyLib)
	if err != nil {
		t.Fatalf("read %s: %v", agentTopologyLib, err)
	}
	path := filepath.Join(t.TempDir(), "agent-topology-lib.sh")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("write agent topology library: %v", err)
	}

	cmd := exec.Command("/bin/bash", "-c", ". \"$1\"; "+script, "bash", path)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run agent topology library: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestAgentTopologyDeclaresEverySupportedAgent(t *testing.T) {
	got := strings.Fields(runAgentTopology(t, "toolbox_agent_names"))
	if strings.Join(got, "\n") != strings.Join(config.SupportedAgents, "\n") {
		t.Fatalf("shell agent topology = %q, SupportedAgents = %q", got, config.SupportedAgents)
	}
}

func TestAgentTopologyOwnsNativeAndSkillRoots(t *testing.T) {
	got := strings.Split(runAgentTopology(t, `
HOME=/test-home
CLAUDE_CONFIG_DIR=/custom-claude
CODEX_HOME=/custom-codex
for agent in $(toolbox_agent_names); do
    printf '%s|%s|%s\n' "$agent" "$(toolbox_agent_home "$agent")" "$(toolbox_agent_skill_root "$agent")"
done
`), "\n")
	want := []string{
		"claude|/custom-claude|/custom-claude/skills",
		"codex|/custom-codex|/test-home/.agents/skills",
		"pi|/test-home/.pi|/test-home/.agents/skills",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("agent roots = %q, want %q", got, want)
	}
}

func TestAgentTopologyVisitsEachActiveSkillRootOnce(t *testing.T) {
	home := t.TempDir()
	claudeHome := filepath.Join(home, "claude")
	if err := os.Mkdir(claudeHome, 0o755); err != nil {
		t.Fatal(err)
	}

	got := strings.Split(runAgentTopology(t, `
claude() { :; }
pi() { :; }
emit() { printf '%s|%s\n' "$1" "$2"; }
toolbox_for_each_active_skill_root emit
`, "HOME="+home, "CLAUDE_CONFIG_DIR="+claudeHome), "\n")
	want := []string{
		"claude|" + filepath.Join(claudeHome, "skills"),
		"cross-agent|" + filepath.Join(home, ".agents", "skills"),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("active skill roots = %q, want %q", got, want)
	}
}

func TestAgentTopologyOwnsClaudeSettingsLock(t *testing.T) {
	home := t.TempDir()
	got := runAgentTopology(t, `
write_settings() { printf written; }
toolbox_with_claude_settings_lock write_settings
printf '|%s' "$([ -f "$HOME/.toolbox-state/.claude-settings.lock" ] && echo locked)"
`, "HOME="+home)
	if got != "written|locked" {
		t.Fatalf("locked writer result = %q, want written|locked", got)
	}
}

// TestAgentTopologyOwnsCodexHooksLock: ~/.codex/hooks.json is one host mount
// every container shares, and a container on an earlier image still has
// Atuin, Herdr and Worktrunk writing it; the cleanup that drops their entries
// takes the same lock.
func TestAgentTopologyOwnsCodexHooksLock(t *testing.T) {
	home := t.TempDir()
	got := runAgentTopology(t, `
write_hooks() { printf written; }
toolbox_with_codex_hooks_lock write_hooks
printf '|%s' "$([ -f "$HOME/.toolbox-state/.codex-hooks.lock" ] && echo locked)"
`, "HOME="+home)
	if got != "written|locked" {
		t.Fatalf("locked writer result = %q, want written|locked", got)
	}
	for path, want := range map[string]string{
		"init.d/25-codex.sh": "toolbox_with_codex_hooks_lock _codex_drop_image_hooks",
		"init.d/65-atuin.sh": `toolbox_with_codex_hooks_lock rm -f "$_atuin_hooks_dir"/codex-*`,
	} {
		if !strings.Contains(readAsset(t, path), want) {
			t.Errorf("%s writes Codex hooks.json without the lock (want %q)", path, want)
		}
	}
}

// TestAgentTopologyRewritesJSONAtomically: one rewrite for every agent JSON
// file. An absent file is read as {}, empty output leaves the file alone, an
// unparseable file is kept and the call fails, and a rewrite keeps the mode.
func TestAgentTopologyRewritesJSONAtomically(t *testing.T) {
	requireTools(t, "jq")
	dir := t.TempDir()
	got := runAgentTopology(t, `
f="$HOME/a/hooks.json"
toolbox_rewrite_json "$f" '.x = 1' && printf '%s|' "$(jq -c . "$f")"
chmod 600 "$f"
toolbox_rewrite_json "$f" '.y = 2' && printf '%s|' "$(stat -c %a "$f")"
toolbox_rewrite_json "$f" 'empty' && printf '%s|' "$(jq -c . "$f")"
printf '{' > "$f"
toolbox_rewrite_json "$f" '.z = 3' || printf 'kept:%s' "$(cat "$f")"
`, "HOME="+dir)
	if want := `{"x":1}|600|{"x":1,"y":2}|kept:{`; got != want {
		t.Errorf("rewrite sequence = %q, want %q", got, want)
	}
}

func TestAgentTopologyShipsInTheRuntimeImage(t *testing.T) {
	dockerfile := readAsset(t, "Dockerfile")
	const copyLine = "COPY --link --chmod=0644 bin/agent-topology-lib.sh /usr/local/lib/toolbox/agent-topology-lib.sh"
	if !strings.Contains(dockerfile, copyLine) {
		t.Fatalf("Dockerfile does not ship Agent Topology with %q", copyLine)
	}
	smokeBody, err := os.ReadFile(smokeTestFile)
	if err != nil {
		t.Fatalf("read smoke test: %v", err)
	}
	if !strings.Contains(string(smokeBody), `check_required "agent-topology-lib"`) {
		t.Fatal("smoke test does not verify the Agent Topology library")
	}
}

func TestAgentTopologyHasOneOwnerAcrossImageScripts(t *testing.T) {
	for _, path := range []string{
		"init.d/02-gh.sh",
		"init.d/10-remove-rtk.sh",
		"init.d/20-cf.sh",
		"init.d/25-codex.sh",
		"init.d/35-statusline.sh",
		"init.d/36-mode-flags.sh",
		"init.d/50-mcp-plugins.sh",
		"init.d/60-glab.sh",
		"init.d/61-herdr.sh",
		"init.d/62-worktrunk.sh",
		"init.d/65-atuin.sh",
		"init.d/80-orca.sh",
		"statusline-command.sh",
		"bin/toolbox-refresh",
	} {
		body := readAsset(t, path)
		if !strings.Contains(body, agentTopologySource) {
			t.Errorf("%s derives agent topology instead of consuming its owner", path)
		}
	}

	entries, err := Assets.ReadDir("assets/init.d")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"statusline-command.sh"}
	for _, entry := range entries {
		paths = append(paths, "init.d/"+entry.Name())
	}
	for _, path := range paths {
		for _, line := range strings.Split(readAsset(t, path), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			for _, duplicate := range []string{
				`${CLAUDE_CONFIG_DIR:-`,
				`${CODEX_HOME:-`,
				`$HOME/.claude`,
				`$HOME/.codex`,
				`$HOME/.pi`,
				`$HOME/.agents`,
				`$HOME/.orca-skills`,
				`.claude-settings.lock`,
				`.codex-hooks.lock`,
			} {
				if strings.Contains(line, duplicate) {
					t.Errorf("%s duplicates Agent Topology fact %q", path, duplicate)
				}
			}
		}
	}
}

// TestAgentWiringDeclaresEverySupportedAgent: each supported agent names where
// its Atuin, Herdr and Worktrunk adapters live. Codex's are an Image Default:
// the gen-codex-config stage builds /etc/codex/hooks.json, where Codex runs
// them with no per-user trust step; the other agents' are init.d members.
func TestAgentWiringDeclaresEverySupportedAgent(t *testing.T) {
	herdr := readAsset(t, "init.d/61-herdr.sh")
	atuin := readAsset(t, "init.d/65-atuin.sh")
	worktrunk := readAsset(t, "init.d/62-worktrunk.sh")
	guardrails := readAsset(t, "init.d/37-agent-guardrails.sh")
	codexCheck := readAsset(t, "bin/codex-hooks-check.sh")
	piWrapper := readAsset(t, "bin/pi")
	dockerfile := readAsset(t, "Dockerfile")
	type adapter struct{ tool, source, want string }
	adapters := map[string][]adapter{
		"claude": {
			{"Herdr", herdr, "_herdr_install_integration claude"},
			{"Atuin", atuin, "atuin setup --only --agent-history --agents claude-code"},
			{"Worktrunk", worktrunk, "_wt_wire_claude"},
			{"Guardrails", guardrails, "toolbox_with_claude_settings_lock _guardrails_wire"},
		},
		"codex": {
			{"Herdr", dockerfile, "CODEX_HOME=/etc/codex herdr integration install codex"},
			{"Atuin", dockerfile, "CODEX_HOME=/etc/codex atuin setup --only --agent-history --agents codex"},
			{"Worktrunk", dockerfile, `"$_wt_codex_events"`},
			{"the hooks check", dockerfile, "codex-hooks-check.sh /etc/codex/hooks.json"},
			{"Guardrails", dockerfile, "toolbox_merge_guardrails /etc/codex/hooks.json"},
			{"Guardrails check", codexCheck, `index($guardrails)`},
		},
		"pi": {
			{"Herdr", herdr, "_herdr_install_integration pi"},
			{"Atuin", atuin, "atuin setup --only --agent-history --agents pi"},
			{"Worktrunk", worktrunk, "_wt_wire_pi"},
			{"Guardrails", piWrapper, "-e /usr/local/lib/toolbox/pi/agent-guardrails.ts"},
		},
	}

	for _, agent := range config.SupportedAgents {
		declared, ok := adapters[agent]
		if !ok {
			t.Errorf("supported agent %q declares no Atuin, Herdr, Worktrunk or guardrails adapter", agent)
			continue
		}
		for _, a := range declared {
			if !strings.Contains(a.source, a.want) {
				t.Errorf("%s wiring for supported agent %q is missing %q", a.tool, agent, a.want)
			}
		}
	}
}
