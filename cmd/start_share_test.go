package cmd

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/client"
	"github.com/spf13/cobra"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/reload"
	"github.com/filippolmt/toolbox/internal/runplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

// startShareCase is a `toolbox <cmd>` start under --profile work: whether a
// Shell runs, the --share set it records (nil: created before the record),
// the --share flag, the share set the start must plan, and the report that
// the Shell keeps its set, when the flag asks for another.
type startShareCase struct {
	label    string
	running  bool
	recorded []string
	flag     []string
	want     []string
	report   string
}

var startShareCases = []startShareCase{
	{label: "no flag takes the recorded set", running: true, recorded: []string{"gh"}, want: []string{"gh"}},
	{label: "the same set proceeds", running: true, recorded: []string{"gh"}, flag: []string{"gh"}, want: []string{"gh"}},
	{label: "another set keeps the recorded one and says so", running: true, recorded: []string{"gh"}, flag: []string{"claude"}, want: []string{"gh"}, report: "runs with --share gh; for --share claude"},
	{label: "a set on a Shell started without one keeps none and says so", running: true, recorded: []string{}, flag: []string{"gh"}, want: []string{}, report: "runs without --share; for --share gh"},
	{label: "an unlabelled Shell takes the flag", running: true, flag: []string{"gh"}, want: []string{"gh"}},
	{label: "a new Shell takes the flag", flag: []string{"gh"}, want: []string{"gh"}},
}

// startCommand is `toolbox orca` or `toolbox herdr` as the start --share
// tests run it: start readies its harness, the daemon left to the test, and
// returns the plan the attach is handed and the run on a workspace.
type startCommand struct {
	name  string
	cmd   *cobra.Command
	share *[]string
	kind  config.SingletonShell
	start func(t *testing.T) (**sessionplan.SessionPlan, func(ws string) error)
}

var startCommands = []startCommand{
	{name: "orca", cmd: orcaCmd, share: &orcaShare, kind: config.OrcaShell, start: func(t *testing.T) (**sessionplan.SessionPlan, func(string) error) {
		attached, _ := orcaHarness(t, "v1.4.262", "toolbox: orca v1.4.262: start x\n"+
			`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#x"}}`+"\n")
		return attached, func(ws string) error { return runOrca(orcaCmd, []string{ws}) }
	}},
	{name: "herdr", cmd: herdrCmd, share: &herdrShare, kind: config.HerdrCoreShell, start: func(t *testing.T) (**sessionplan.SessionPlan, func(string) error) {
		attached, _ := herdrHarness(t, fakeHerdrCore{})
		return attached, func(ws string) error { return runHerdr(herdrCmd, []string{ws}) }
	}},
}

// runningGh is a running Shell on ws that records the --share set gh.
func runningGh(ws string) runningOrcaDaemon {
	return runningOrcaDaemon{version: "v1.4.262", workspace: ws, labels: runplan.ShareLabels([]string{"gh"})}
}

// afterShell runs mark once the attach the harness set up has run.
func afterShell(mark func()) {
	harnessShell := shellFn
	shellFn = func(ctx context.Context, cli client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
		mark()
		return harnessShell(ctx, cli, p)
	}
}

// captureOut collects what cmd prints until t ends.
func captureOut(t *testing.T, cmd *cobra.Command) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	cmd.SetOut(&out)
	t.Cleanup(func() { cmd.SetOut(nil) })
	return &out
}

// `toolbox orca` and `toolbox herdr` on a running Shell plan the --share set
// it records, and say so when the flag asks for another; a new or unlabelled
// Shell takes the flag's.
func TestStartPlansTheRecordedShareSet(t *testing.T) {
	for _, c := range startCommands {
		for _, tc := range startShareCases {
			t.Run(c.name+"/"+tc.label, func(t *testing.T) {
				attached, run := c.start(t)
				ws := sessionWorkspace(t, "src")
				var labels map[string]string
				if tc.recorded != nil {
					labels = runplan.ShareLabels(tc.recorded)
				}
				newDockerClient = func() (client.APIClient, error) {
					if !tc.running {
						return orcaDaemon{}, nil
					}
					return runningOrcaDaemon{version: "v1.4.262", workspace: ws, labels: labels}, nil
				}
				underProfileWork(t, c.cmd, c.share, tc.flag)
				out := captureOut(t, c.cmd)

				if err := run(ws); err != nil {
					t.Fatalf("start: %v", err)
				}
				p := *attached
				if p == nil {
					t.Fatal("no session planned")
				}
				if !slices.Equal(p.Share, tc.want) {
					t.Errorf("planned share = %q, want %q", p.Share, tc.want)
				}
				// The binds follow: gh is on the host's root only when the set shares it.
				i := slices.IndexFunc(p.Binds, func(b mountplan.Bind) bool { return b.Target == "/home/toolbox/.config/gh" })
				if i < 0 {
					t.Fatal("no gh bind planned")
				}
				if host := !strings.Contains(p.Binds[i].Source, "profiles"); host != slices.Contains(tc.want, "gh") {
					t.Errorf("gh bind = %s, want it on the host's root: %v", p.Binds[i], slices.Contains(tc.want, "gh"))
				}
				switch {
				case tc.report != "" && !strings.Contains(out.String(), tc.report+", "+c.kind.Stop()+" first"):
					t.Errorf("output %q lacks %q naming %s", out.String(), tc.report, c.kind.Stop())
				case tc.report == "" && strings.Contains(out.String(), "for --share"):
					t.Errorf("output %q reports a --share mismatch", out.String())
				}
			})
		}
	}
}

// assertKeptGh checks a start asking for --share claude on a Shell that
// records gh: the Shell is planned with gh, and out says so naming kind's
// stop.
func assertKeptGh(t *testing.T, p *sessionplan.SessionPlan, out string, kind config.SingletonShell) {
	t.Helper()
	if p == nil {
		t.Fatal("no session planned")
	}
	if !slices.Equal(p.Share, []string{"gh"}) {
		t.Errorf("planned share %q, want the recorded [gh]", p.Share)
	}
	if want := "runs with --share gh; for --share claude, " + kind.Stop() + " first"; !strings.Contains(out, want) {
		t.Errorf("output %q lacks %q", out, want)
	}
}

// An accepted refresh recreates the Shell with the --share set it records,
// which the create records again, and says so when the flag asked for
// another, with no join report of the Shell it replaced.
func TestStartRefreshAcceptedKeepsTheRecordedShareSet(t *testing.T) {
	for _, c := range startCommands {
		t.Run(c.name, func(t *testing.T) {
			attached, run := c.start(t)
			ws := sessionWorkspace(t, "src")
			replaced := false
			newDockerClient = func() (client.APIClient, error) {
				return replacingDaemon{runningOrcaDaemon: runningGh(ws), replaced: &replaced}, nil
			}
			afterShell(func() { replaced = true })
			underProfileWork(t, c.cmd, c.share, []string{"claude"})
			out := captureOut(t, c.cmd)

			if err := run(ws); err != nil {
				t.Fatalf("start: %v", err)
			}
			assertKeptGh(t, *attached, out.String(), c.kind)
			if strings.Contains(out.String(), "already running") {
				t.Errorf("output %q reports a join of the Shell it replaced", out.String())
			}
		})
	}
}

// The kept --share set is reported, like the workspace, only for a Shell the
// re-read confirms joined or replaced.
func TestStartUnreadableRereadPrintsNoShareReport(t *testing.T) {
	for _, c := range startCommands {
		t.Run(c.name, func(t *testing.T) {
			_, run := c.start(t)
			ws := sessionWorkspace(t, "src")
			ran := false
			newDockerClient = func() (client.APIClient, error) {
				return unreadableAfterDaemon{runningOrcaDaemon: runningGh(ws), sessionRan: &ran}, nil
			}
			afterShell(func() { ran = true })
			underProfileWork(t, c.cmd, c.share, []string{"claude"})
			out := captureOut(t, c.cmd)

			if err := run(ws); err != nil {
				t.Fatalf("start: %v", err)
			}
			if strings.Contains(out.String(), "for --share") {
				t.Errorf("output %q reports a --share the re-read could not confirm kept", out.String())
			}
		})
	}
}

// A Shell that is gone by the start is created anew with the --share set the
// start planned, the one it found recorded, so a flag asking for another is
// reported as for a join: the plan is built before the start can tell.
func TestStartOnAVanishedShellReportsTheShareSetItPlanned(t *testing.T) {
	for _, c := range startCommands {
		t.Run(c.name, func(t *testing.T) {
			attached, run := c.start(t)
			ws := sessionWorkspace(t, "src")
			reads := 0 // the start's own inspect finds the Shell; every later one, none
			newDockerClient = func() (client.APIClient, error) {
				if reads++; reads == 1 {
					return runningGh(ws), nil
				}
				return orcaDaemon{}, nil
			}
			underProfileWork(t, c.cmd, c.share, []string{"claude"})
			out := captureOut(t, c.cmd)

			if err := run(ws); err != nil {
				t.Fatalf("start: %v", err)
			}
			assertKeptGh(t, *attached, out.String(), c.kind)
		})
	}
}
