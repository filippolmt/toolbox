package cmd

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	dockercontainer "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/spf13/cobra"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/container"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/orca"
	"github.com/filippolmt/toolbox/internal/reload"
	"github.com/filippolmt/toolbox/internal/runplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

// orcaDaemon answers the one call `toolbox orca` makes before the attach: is
// an Orca Shell already there. None is.
type orcaDaemon struct{ stubDaemon }

func (orcaDaemon) ContainerInspect(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	return client.ContainerInspectResult{}, cerrdefs.ErrNotFound
}

// fakeDesktop is an Orca desktop app reporting version ("" is no app) whose
// pairing store holds envs. Changes to the store land in log when set.
type fakeDesktop struct {
	version string
	envs    []orca.Environment
	log     *[]string
}

func (d fakeDesktop) Version() (string, error)                  { return d.version, nil }
func (d fakeDesktop) Environments() ([]orca.Environment, error) { return d.envs, nil }
func (d fakeDesktop) OpenPairingLink(url string) error          { return d.note("open " + url) }
func (d fakeDesktop) AddEnvironment(name, url string) error {
	return d.note("add " + name + " " + url)
}
func (d fakeDesktop) RemoveEnvironment(name string) error { return d.note("rm " + name) }

func (d fakeDesktop) note(call string) error {
	if d.log != nil {
		*d.log = append(*d.log, call)
	}
	return nil
}

// fakeOffer makes the Orca Shell's server offer orca://pair?code=<container>
// and returns the containers asked.
func fakeOffer(t *testing.T) *[]string {
	t.Helper()
	orig := orcaOffer
	t.Cleanup(func() { orcaOffer = orig })
	var asked []string
	orcaOffer = func(_ context.Context, _ client.APIClient, container string) (string, error) {
		asked = append(asked, container)
		return "orca://pair?code=" + container, nil
	}
	return &asked
}

// orcaHarness sets the orca flag globals and cfg, and returns the plan the
// attach was handed plus whether the Docker client was ever built. The fake
// attach writes record into the plan's server log, as the server would.
func orcaHarness(t *testing.T, version, record string) (**sessionplan.SessionPlan, *bool) {
	t.Helper()
	sessionHarness(t)
	origCfg, origVersion, origProfile, origDesktop := cfg, orcaVersion, orcaProfile, orcaDesktop
	t.Cleanup(func() { cfg, orcaVersion, orcaProfile, orcaDesktop = origCfg, origVersion, origProfile, origDesktop })
	cfg, orcaVersion, orcaProfile, orcaDesktop = &config.Config{Shell: "zsh"}, version, "", fakeDesktop{}
	fakeOffer(t)

	built := false
	newDockerClient = func() (client.APIClient, error) {
		built = true
		return orcaDaemon{}, nil
	}
	var attached *sessionplan.SessionPlan
	shellFn = func(_ context.Context, _ client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
		attached = p
		log := p.OrcaLogPath()
		if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(log, []byte(record), 0o600)
	}
	return &attached, &built
}

func TestOrcaRefusesAMalformedVersionBeforePlanning(t *testing.T) {
	attached, built := orcaHarness(t, "latest", "")
	err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")})
	if err == nil || !strings.Contains(err.Error(), "--version") {
		t.Fatalf("runOrca = %v, want a --version refusal", err)
	}
	if *built || *attached != nil {
		t.Error("a malformed version reached the daemon or the attach")
	}
}

func TestOrcaStartsTheOrcaShellAndAddsItsEnvironmentToTheDesktopApp(t *testing.T) {
	attached, _ := orcaHarness(t, "1.4.262",
		`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#fresh"}}`+"\n")
	var calls []string
	orcaDesktop = fakeDesktop{envs: []orca.Environment{{Name: "laptop"}}, log: &calls}
	asked := fakeOffer(t)
	orcaCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	ws := sessionWorkspace(t, "src")
	if err := runOrca(orcaCmd, []string{ws}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	p := *attached
	if p == nil || p.ContainerName != "toolbox-orca" || !p.Detached {
		t.Fatalf("attached plan = %+v, want the detached toolbox-orca", p)
	}
	if got := sessionplan.EnvValue(p.Env, sessionplan.OrcaVersionEnv); got != "v1.4.262" {
		t.Errorf("%s = %q, want the normalised tag", sessionplan.OrcaVersionEnv, got)
	}
	if got := sessionplan.EnvValue(p.Env, sessionplan.HostWorkspaceEnv); got != ws {
		t.Errorf("workspace = %q, want the dir argument %q", got, ws)
	}
	if !slices.Equal(*asked, []string{"toolbox-orca"}) || !slices.Equal(calls, []string{"add toolbox orca://pair?code=toolbox-orca"}) {
		t.Errorf("offers from %q, desktop calls %q; want toolbox added from the Orca Shell's offer", *asked, calls)
	}
}

func TestOrcaMakesNoPairingCallWhenTheAppHasTheEnvironment(t *testing.T) {
	orcaHarness(t, "1.4.262", readyRecord)
	var calls []string
	orcaDesktop = fakeDesktop{envs: []orca.Environment{{Name: "toolbox"}}, log: &calls}
	asked := fakeOffer(t)
	orcaCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if len(*asked) != 0 || len(calls) != 0 {
		t.Errorf("offers from %q, desktop calls %q; want none", *asked, calls)
	}
}

// staleShellEnv is the app's environment for the Orca Shell, left from the
// server an earlier start ran.
var staleShellEnv = orca.Environment{Name: "toolbox", RuntimeID: "old-runtime", Endpoints: []string{"ws://127.0.0.1:6768"}}

// TestOrcaRePairsAnEnvironmentOfAnotherServer: a recreated data volume gives
// the server a new runtime ID, and the environment the app kept from the old
// one cannot connect, so the start replaces it.
func TestOrcaRePairsAnEnvironmentOfAnotherServer(t *testing.T) {
	orcaHarness(t, "1.4.262",
		`{"type":"orca_server_ready","runtimeId":"new-runtime","pairing":{"available":true,"url":"orca://pair#fresh","endpoint":"ws://127.0.0.1:6768"}}`+"\n")
	var calls []string
	orcaDesktop = fakeDesktop{envs: []orca.Environment{staleShellEnv}, log: &calls}
	orcaCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	want := []string{"rm toolbox", "add toolbox orca://pair?code=toolbox-orca"}
	if !slices.Equal(calls, want) {
		t.Errorf("desktop calls %q, want %q", calls, want)
	}
}

func TestOrcaUnderAProfileAddsTheProfileNamedEnvironment(t *testing.T) {
	orcaHarness(t, "1.4.262", readyRecord)
	orcaProfile = "work"
	var calls []string
	orcaDesktop = fakeDesktop{envs: []orca.Environment{{Name: "toolbox"}}, log: &calls}
	orcaCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if !slices.Equal(calls, []string{"add toolbox-work orca://pair?code=toolbox-orca-work"}) {
		t.Errorf("desktop calls %q, want toolbox-work added from toolbox-orca-work", calls)
	}
}

func TestOrcaPairRemovesAndReAddsTheEnvironment(t *testing.T) {
	orcaHarness(t, "", "")
	orcaProfile = "work"
	var calls []string
	orcaDesktop = fakeDesktop{envs: []orca.Environment{{Name: "toolbox"}, {Name: "toolbox-work"}}, log: &calls}
	orcaPairCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaPairCmd.SetOut(nil) })

	if err := runOrcaPair(orcaPairCmd, nil); err != nil {
		t.Fatalf("runOrcaPair: %v", err)
	}
	want := []string{"rm toolbox-work", "add toolbox-work orca://pair?code=toolbox-orca-work"}
	if !slices.Equal(calls, want) {
		t.Errorf("desktop calls %q, want %q", calls, want)
	}
}

const readyRecord = `{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#fresh"}}` + "\n"

func TestOrcaWithoutVersionRunsTheDesktopAppsVersion(t *testing.T) {
	attached, _ := orcaHarness(t, "", readyRecord)
	orcaDesktop = fakeDesktop{version: "1.4.300"}
	orcaCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if got := sessionplan.EnvValue((*attached).Env, sessionplan.OrcaVersionEnv); got != "v1.4.300" {
		t.Errorf("%s = %q, want the desktop app's version", sessionplan.OrcaVersionEnv, got)
	}
}

func TestOrcaWithoutVersionOrDesktopAppNamesBothRemediesAndCreatesNoContainer(t *testing.T) {
	attached, _ := orcaHarness(t, "", readyRecord)
	// Cobra's own required-flag check runs before RunE: it must let this through.
	if err := orcaCmd.ValidateRequiredFlags(); err != nil {
		t.Fatalf("cobra refuses toolbox orca without --version: %v", err)
	}
	err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")})
	if err == nil || !strings.Contains(err.Error(), "install Orca") || !strings.Contains(err.Error(), "--version") {
		t.Fatalf("runOrca = %v, want an error naming the desktop app and --version", err)
	}
	// The daemon is asked only whether an Orca Shell runs (none does here).
	if *attached != nil {
		t.Error("the missing version reached the attach")
	}
}

func TestOrcaVersionFlagWinsOverTheDesktopApp(t *testing.T) {
	attached, _ := orcaHarness(t, "1.4.262", readyRecord)
	orcaDesktop = fakeDesktop{version: "1.4.300"}
	orcaCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if got := sessionplan.EnvValue((*attached).Env, sessionplan.OrcaVersionEnv); got != "v1.4.262" {
		t.Errorf("%s = %q, want the --version tag", sessionplan.OrcaVersionEnv, got)
	}
}

// stoppingDaemon is a daemon (orcaDaemon: no singleton Shell yet;
// runningOrcaDaemon: one running) recording the containers stopped and
// removed. The orca and herdr command tests share it.
type stoppingDaemon struct {
	client.APIClient
	stopped *[]string
}

func (d stoppingDaemon) ContainerStop(_ context.Context, name string, _ client.ContainerStopOptions) (client.ContainerStopResult, error) {
	*d.stopped = append(*d.stopped, "stop "+name)
	return client.ContainerStopResult{}, nil
}

func (d stoppingDaemon) ContainerRemove(_ context.Context, name string, _ client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	*d.stopped = append(*d.stopped, "remove "+name)
	return client.ContainerRemoveResult{}, nil
}

// An installer that starts no server (offline, nothing cached, or an exit no
// explicit check names) fails the command with its reason and removes the
// Orca Shell: none is left running empty.
func TestOrcaStopsTheOrcaShellWhenNoServerIsReady(t *testing.T) {
	for _, tc := range []struct{ name, log, reason string }{
		{"offline", "toolbox: orca: fatal: could not download Orca server v1.4.262 and no server is cached\n", "no server is cached"},
		{"unexpected exit", "toolbox: orca: fatal: the start stopped with status 2 before any server was ready; see the lines above\n" +
			"toolbox: orca: server stopped with status 2\n", "status 2 before any server was ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orcaHarness(t, "1.4.262", "toolbox: orca v1.4.262: start x\n"+tc.log)
			var stopped []string
			newDockerClient = func() (client.APIClient, error) {
				return stoppingDaemon{APIClient: orcaDaemon{}, stopped: &stopped}, nil
			}

			err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")})
			if !errors.Is(err, orca.ErrNotStarted) || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("runOrca = %v, want ErrNotStarted with the reason", err)
			}
			if got := strings.Join(stopped, ", "); got != "stop toolbox-orca, remove toolbox-orca" {
				t.Errorf("daemon calls %q, want toolbox-orca stopped and removed", got)
			}
		})
	}
}

// A server that reported ready and then stopped fails the command but leaves the
// Orca Shell up: its log says why, and toolbox orca stop removes it.
func TestOrcaKeepsTheOrcaShellWhenItsServerStopped(t *testing.T) {
	orcaHarness(t, "1.4.262", "toolbox: orca v1.4.262: start x\n"+
		`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#x"}}`+"\n"+
		"toolbox: orca: server stopped with status 1\n")
	var stopped []string
	newDockerClient = func() (client.APIClient, error) {
		return stoppingDaemon{APIClient: orcaDaemon{}, stopped: &stopped}, nil
	}

	err := runOrca(orcaCmd, []string{sessionWorkspace(t, "src")})
	if err == nil || errors.Is(err, orca.ErrNotStarted) || !strings.Contains(err.Error(), "keeps running") {
		t.Fatalf("runOrca = %v, want a stopped-server error that keeps the Orca Shell", err)
	}
	if len(stopped) != 0 {
		t.Errorf("daemon calls %q, want the Orca Shell left up", stopped)
	}
}

// The offline fallback's warning reaches the user beside the pairing link.
func TestOrcaRelaysTheOfflineFallbackWarning(t *testing.T) {
	orcaHarness(t, "1.4.262", "toolbox: orca v1.4.262: start x\n"+
		"toolbox: orca: warning: could not download Orca server v1.4.262; starting the cached v1.4.200 instead\n"+
		`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#fresh"}}`+"\n")
	orcaCmd.SetOut(&bytes.Buffer{})
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	var err error
	stderr := captureCmdStderr(t, func() { err = runOrca(orcaCmd, []string{sessionWorkspace(t, "src")}) })
	if err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if !strings.Contains(stderr, "v1.4.262") || !strings.Contains(stderr, "v1.4.200") {
		t.Errorf("stderr %q lacks the warning naming both versions", stderr)
	}
}

func TestOrcaShellWithoutAnOrcaShellPointsAtToolboxOrca(t *testing.T) {
	attached, _ := orcaHarness(t, "", "")
	err := runOrcaShell(orcaShellCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "start it with toolbox orca") {
		t.Fatalf("runOrcaShell = %v, want an error pointing at toolbox orca", err)
	}
	if *attached != nil {
		t.Error("`toolbox orca shell` with no Orca Shell reached the attach")
	}
}

// runningOrcaDaemon answers that a singleton Shell is up, detached, and was
// started on workspace (the Orca Shell at version). The herdr command tests
// use it for the Herdr Core Shell.
type runningOrcaDaemon struct {
	stubDaemon
	version, workspace string
	env                []string          // more env on the running container
	labels             map[string]string // more labels on the running container
}

func (d runningOrcaDaemon) ContainerInspect(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	return client.ContainerInspectResult{Container: dockercontainer.InspectResponse{
		ID:         "orca1",
		HostConfig: &dockercontainer.HostConfig{AutoRemove: true},
		State:      &dockercontainer.State{Running: true},
		Config: &dockercontainer.Config{
			Labels: mergeLabels(runplan.DetachedLabels(), d.labels),
			Env:    append([]string{sessionplan.OrcaVersionEnv + "=" + d.version, sessionplan.HostWorkspaceEnv + "=" + d.workspace}, d.env...),
		},
	}}, nil
}

// ContainerTop answers nothing: a Detached Shell Refresh's look at the
// process table finds no Shell to call quiescent.
func (runningOrcaDaemon) ContainerTop(context.Context, string, client.ContainerTopOptions) (client.ContainerTopResult, error) {
	return client.ContainerTopResult{}, errors.New("no process table")
}

// The terminal is planned as the Orca Shell it joins — its version and
// workspace, not a detached start — and a Session Reload from it re-enters
// `toolbox orca shell` with the profile, so the recreate restarts the server.
func TestOrcaShellPlansTheRunningOrcaShellAndReentersIt(t *testing.T) {
	attached, _ := orcaHarness(t, "", "")
	ws := sessionWorkspace(t, "src")
	newDockerClient = func() (client.APIClient, error) {
		return runningOrcaDaemon{version: "v1.4.262", workspace: ws}, nil
	}
	shellFn = func(_ context.Context, _ client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
		*attached = p
		return &reload.From{Container: p.ContainerName}, nil
	}
	exec := stubExecSelf(t, "/usr/local/bin/toolbox")
	orcaShellCmd.InheritedFlags() // merges the persistent --profile, as cobra's parse does
	if err := orcaShellCmd.Flags().Set("profile", "work"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { orcaShellCmd.Flags().Lookup("profile").Changed = false })

	_ = runOrcaShell(orcaShellCmd, nil) // the exec stub reports the reload as an error

	p := *attached
	if p == nil || p.ContainerName != "toolbox-orca-work" || p.Detached {
		t.Fatalf("attached plan = %+v, want an attached toolbox-orca-work", p)
	}
	if got := sessionplan.EnvValue(p.Env, sessionplan.OrcaVersionEnv); got != "v1.4.262" {
		t.Errorf("%s = %q, want the running Orca Shell's", sessionplan.OrcaVersionEnv, got)
	}
	if got := sessionplan.EnvValue(p.Env, sessionplan.HostWorkspaceEnv); got != ws {
		t.Errorf("workspace = %q, want the running Orca Shell's %q", got, ws)
	}
	want := []string{"/usr/local/bin/toolbox", "orca", "shell", "--profile", "work"}
	if !slices.Equal(exec.argv, want) {
		t.Errorf("reload argv = %q, want %q", exec.argv, want)
	}
}

func mergeLabels(base, more map[string]string) map[string]string {
	maps.Copy(base, more)
	return base
}

// shareCase is a `<cmd> shell` against a running singleton Shell: the --share
// set it records (nil: created before the record), the --share flag, and the
// share set the terminal must be planned with, or the refusal it must meet.
type shareCase struct {
	label    string
	recorded []string
	flag     []string
	want     []string
	refusal  string
}

var shareCases = []shareCase{
	{label: "no flag takes the recorded set", recorded: []string{"gh"}, want: []string{"gh"}},
	{label: "the same set proceeds", recorded: []string{"gh"}, flag: []string{"gh"}, want: []string{"gh"}},
	{label: "another set is refused", recorded: []string{"gh"}, flag: []string{"claude"}, refusal: "was started with --share gh"},
	{label: "a set on a Shell started without one is refused", recorded: []string{}, flag: []string{"gh"}, refusal: "was started without --share"},
	{label: "an unlabelled Shell takes the flag", flag: []string{"gh"}, want: []string{"gh"}},
	// bridge is always shared, and an empty token names nothing: neither
	// changes the binds, so neither is a different set.
	{label: "the always-shared bridge is no different set", recorded: []string{"gh"}, flag: []string{"bridge", "gh"}, want: []string{"gh"}},
	{label: "an empty token is no different set", recorded: []string{"gh"}, flag: []string{"gh", ""}, want: []string{"gh"}},
}

// underProfileWork runs cmd under --profile work with its --share variable
// share set to flag, both restored when t ends.
func underProfileWork(t *testing.T, cmd *cobra.Command, share *[]string, flag []string) {
	t.Helper()
	origShare := *share
	t.Cleanup(func() { *share = origShare })
	*share = flag
	cmd.InheritedFlags() // merges the persistent --profile, as cobra's parse does
	if err := cmd.Flags().Set("profile", "work"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Flags().Lookup("profile").Changed = false })
}

// runShareCase runs a `<cmd> shell` share case: run is the subcommand cmd,
// under --profile work, with its --share variable share set to the flag,
// against a running Shell carrying labels.
func runShareCase(t *testing.T, tc shareCase, cmd *cobra.Command, share *[]string, attached **sessionplan.SessionPlan, stop string, run func(labels map[string]string) error) {
	t.Helper()
	underProfileWork(t, cmd, share, tc.flag)
	var labels map[string]string
	if tc.recorded != nil {
		labels = runplan.ShareLabels(tc.recorded)
	}
	err := run(labels)
	p := *attached
	if tc.refusal != "" {
		if err == nil || !strings.Contains(err.Error(), tc.refusal) || !strings.Contains(err.Error(), stop) {
			t.Fatalf("err = %v, want a refusal saying %q and naming %s", err, tc.refusal, stop)
		}
		if p != nil {
			t.Error("a refused --share reached the attach")
		}
		return
	}
	if p == nil {
		t.Fatalf("no attach: %v", err)
	}
	if !slices.Equal(p.Share, tc.want) {
		t.Errorf("planned share = %q, want %q", p.Share, tc.want)
	}
	// The binds follow: gh stays on the host's root, not the profile's.
	i := slices.IndexFunc(p.Binds, func(b mountplan.Bind) bool { return b.Target == "/home/toolbox/.config/gh" })
	if i < 0 {
		t.Fatal("no gh bind planned")
	}
	if strings.Contains(p.Binds[i].Source, "profiles") {
		t.Errorf("gh bind = %s, want it on the host's ~/.toolbox root", p.Binds[i])
	}
}

// `toolbox orca shell` plans with the --share set the running Orca Shell
// records, and refuses one that differs; one created before the record keeps
// the flag's.
func TestOrcaShellPlansTheRecordedShareSet(t *testing.T) {
	for _, tc := range shareCases {
		t.Run(tc.label, func(t *testing.T) {
			attached, _ := orcaHarness(t, "", "")
			ws := sessionWorkspace(t, "src")
			runShareCase(t, tc, orcaShellCmd, &orcaShellShare, attached, "toolbox orca stop", func(labels map[string]string) error {
				newDockerClient = func() (client.APIClient, error) {
					return runningOrcaDaemon{version: "v1.4.262", workspace: ws, labels: labels}, nil
				}
				return runOrcaShell(orcaShellCmd, nil)
			})
		})
	}
}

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

// runStartShareCase runs a start share case: run is the start command cmd,
// under --profile work, with its --share variable share set to the flag,
// against labels (nil: unlabelled) on a running Shell when tc.running; a
// report names stop.
func runStartShareCase(t *testing.T, tc startShareCase, cmd *cobra.Command, share *[]string, attached **sessionplan.SessionPlan, stop string, run func(labels map[string]string) error) {
	t.Helper()
	underProfileWork(t, cmd, share, tc.flag)
	var out bytes.Buffer
	cmd.SetOut(&out)
	t.Cleanup(func() { cmd.SetOut(nil) })
	var labels map[string]string
	if tc.recorded != nil {
		labels = runplan.ShareLabels(tc.recorded)
	}
	if err := run(labels); err != nil {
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
	case tc.report != "" && !strings.Contains(out.String(), tc.report+", "+stop+" first"):
		t.Errorf("output %q lacks %q naming %s", out.String(), tc.report, stop)
	case tc.report == "" && strings.Contains(out.String(), "for --share"):
		t.Errorf("output %q reports a --share mismatch", out.String())
	}
}

// `toolbox orca` on a running Orca Shell plans the --share set it records,
// and says so when the flag asks for another; a new or unlabelled Shell takes
// the flag's.
func TestOrcaPlansTheRecordedShareSet(t *testing.T) {
	for _, tc := range startShareCases {
		t.Run(tc.label, func(t *testing.T) {
			attached, _ := orcaHarness(t, "v1.4.262", "toolbox: orca v1.4.262: start x\n"+
				`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#running"}}`+"\n")
			ws := sessionWorkspace(t, "src")
			runStartShareCase(t, tc, orcaCmd, &orcaShare, attached, "toolbox orca stop", func(labels map[string]string) error {
				newDockerClient = func() (client.APIClient, error) {
					if !tc.running {
						return orcaDaemon{}, nil
					}
					return runningOrcaDaemon{version: "v1.4.262", workspace: ws, labels: labels}, nil
				}
				return runOrca(orcaCmd, []string{ws})
			})
		})
	}
}

// A Shell that is gone by the start is created anew with the --share set the
// start planned, the one it found recorded, so a flag asking for another is
// reported as for a join: the plan is built before the start can tell.
func TestStartOnAVanishedShellReportsTheShareSetItPlanned(t *testing.T) {
	ws := ""
	for _, c := range []struct {
		name  string
		cmd   *cobra.Command
		share *[]string
		stop  string
		start func(t *testing.T) (**sessionplan.SessionPlan, func() error)
	}{
		{"orca", orcaCmd, &orcaShare, "toolbox orca stop", func(t *testing.T) (**sessionplan.SessionPlan, func() error) {
			attached, _ := orcaHarness(t, "v1.4.262", "toolbox: orca v1.4.262: start x\n"+
				`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#new"}}`+"\n")
			return attached, func() error { return runOrca(orcaCmd, []string{ws}) }
		}},
		{"herdr", herdrCmd, &herdrShare, "toolbox herdr stop", func(t *testing.T) (**sessionplan.SessionPlan, func() error) {
			attached, _ := herdrHarness(t, fakeHerdrCore{})
			return attached, func() error { return runHerdr(herdrCmd, []string{ws}) }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			attached, run := c.start(t)
			ws = sessionWorkspace(t, "src")
			reads := 0 // the start's own inspect finds the Shell; every later one, none
			newDockerClient = func() (client.APIClient, error) {
				if reads++; reads == 1 {
					return runningOrcaDaemon{version: "v1.4.262", workspace: ws, labels: runplan.ShareLabels([]string{"gh"})}, nil
				}
				return orcaDaemon{}, nil
			}
			underProfileWork(t, c.cmd, c.share, []string{"claude"})
			var out bytes.Buffer
			c.cmd.SetOut(&out)
			t.Cleanup(func() { c.cmd.SetOut(nil) })

			if err := run(); err != nil {
				t.Fatalf("start: %v", err)
			}
			if p := *attached; p == nil || !slices.Equal(p.Share, []string{"gh"}) {
				t.Fatalf("attached plan %+v, want one planned with the recorded [gh]", p)
			}
			if want := "runs with --share gh; for --share claude, " + c.stop + " first"; !strings.Contains(out.String(), want) {
				t.Errorf("output %q lacks %q", out.String(), want)
			}
		})
	}
}

// A second `toolbox orca` joins the running Orca Shell: the real attach with
// a daemon that knows no create (the stub panics on any call it does not
// answer), and a report of what is running and where, not a fresh start.
func TestOrcaJoinMakesNoCreateAndPrintsStateAndEndpoint(t *testing.T) {
	orcaHarness(t, "1.5.0", "")
	ws := sessionWorkspace(t, "src")
	newDockerClient = func() (client.APIClient, error) {
		return runningOrcaDaemon{version: "v1.4.262", workspace: ws}, nil
	}
	shellFn = func(ctx context.Context, cli client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
		log := p.OrcaLogPath()
		if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(log, []byte("toolbox: orca v1.4.262: start x\n"+
			`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#running"}}`+"\n"), 0o600); err != nil {
			return nil, err
		}
		return container.Shell(ctx, cli, p)
	}
	var out bytes.Buffer
	orcaCmd.SetOut(&out)
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{ws}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	for _, want := range []string{"already running", "v1.4.262", "to run v1.5.0, toolbox orca stop first", "127.0.0.1:" + sessionplan.OrcaPort} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q lacks %q", out.String(), want)
		}
	}
}

// TestOrcaJoinRePairsAnEnvironmentOfAnotherServer: a join reads the running
// Orca Shell's latest start from the top of the log, and an environment the
// app kept from an earlier start's server is replaced there too.
func TestOrcaJoinRePairsAnEnvironmentOfAnotherServer(t *testing.T) {
	orcaHarness(t, "1.4.262", "")
	ws := sessionWorkspace(t, "src")
	newDockerClient = func() (client.APIClient, error) {
		return runningOrcaDaemon{version: "v1.4.262", workspace: ws}, nil
	}
	shellFn = func(ctx context.Context, cli client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
		log := p.OrcaLogPath()
		if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(log, []byte("toolbox: orca v1.4.262: start x\n"+
			`{"type":"orca_server_ready","runtimeId":"old-runtime","pairing":{"available":true,"url":"orca://pair#old","endpoint":"ws://127.0.0.1:6768"}}`+"\n"+
			"toolbox: orca: server stopped with status 0\n"+
			"toolbox: orca v1.4.262: start y\n"+
			`{"type":"orca_server_ready","runtimeId":"new-runtime","pairing":{"available":true,"url":"orca://pair#new","endpoint":"ws://127.0.0.1:6768"}}`+"\n"), 0o600); err != nil {
			return nil, err
		}
		return container.Shell(ctx, cli, p)
	}
	var calls []string
	orcaDesktop = fakeDesktop{envs: []orca.Environment{staleShellEnv}, log: &calls}
	var out bytes.Buffer
	orcaCmd.SetOut(&out)
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{ws}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if !strings.Contains(out.String(), "already running") {
		t.Fatalf("output %q does not report a join", out.String())
	}
	want := []string{"rm toolbox", "add toolbox orca://pair?code=toolbox-orca"}
	if !slices.Equal(calls, want) {
		t.Errorf("desktop calls %q, want %q", calls, want)
	}
}

// A second `toolbox orca` with no dir and no orca_workspace joins the running
// Orca Shell on its own workspace, whatever the version resolves from: with no
// desktop app and no --version its version stands in too, and only a version
// asked for that differs from the running one carries the mismatch note.
func TestOrcaJoinWithoutADirReportsTheRunningOrcaShell(t *testing.T) {
	for _, tc := range []struct {
		name, flag, app string
		mismatch        bool
	}{
		{name: "no app, no --version"},
		{name: "desktop app installed", app: "1.4.262"},
		{name: "--version differs", flag: "1.5.0", mismatch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orcaHarness(t, tc.flag, "")
			orcaDesktop = fakeDesktop{version: tc.app}
			ws := sessionWorkspace(t, "src")
			newDockerClient = func() (client.APIClient, error) {
				return runningOrcaDaemon{version: "v1.4.262", workspace: ws}, nil
			}
			shellFn = func(ctx context.Context, cli client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
				log := p.OrcaLogPath()
				if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
					return nil, err
				}
				if err := os.WriteFile(log, []byte("toolbox: orca v1.4.262: start x\n"+
					`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#running"}}`+"\n"), 0o600); err != nil {
					return nil, err
				}
				return container.Shell(ctx, cli, p)
			}
			var out bytes.Buffer
			orcaCmd.SetOut(&out)
			t.Cleanup(func() { orcaCmd.SetOut(nil) })

			if err := runOrca(orcaCmd, nil); err != nil {
				t.Fatalf("runOrca: %v", err)
			}
			for _, want := range []string{"already running Orca v1.4.262", "127.0.0.1:" + sessionplan.OrcaPort} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output %q lacks %q", out.String(), want)
				}
			}
			if got := strings.Contains(out.String(), "to run v1.5.0, toolbox orca stop first"); got != tc.mismatch {
				t.Errorf("output %q: version-mismatch note = %v, want %v", out.String(), got, tc.mismatch)
			}
		})
	}
}

// A join serves the running Orca Shell's tree: a workspace asked for, by the
// dir argument or orca_workspace, that differs from it is not applied, and the
// report says so the way it does for a version.
func TestOrcaJoinReportsAWorkspaceMismatch(t *testing.T) {
	for _, tc := range []struct {
		name, arg, key string
		link, mismatch bool
	}{
		{name: "same dir argument", arg: "src"},
		{name: "dir argument linking to it", arg: "src", link: true},
		{name: "other dir argument", arg: "other", mismatch: true},
		{name: "other orca_workspace", key: "other", mismatch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orcaHarness(t, "v1.4.262", "")
			running, other := sessionWorkspace(t, "src"), sessionWorkspace(t, "other")
			var args []string
			if tc.arg != "" {
				args = []string{sessionWorkspace(t, tc.arg)}
			}
			if tc.link {
				args[0] = linkTo(t, running, "src-link")
			}
			if tc.key != "" {
				cfg.OrcaWorkspace = sessionWorkspace(t, tc.key)
			}
			newDockerClient = func() (client.APIClient, error) {
				return runningOrcaDaemon{version: "v1.4.262", workspace: running}, nil
			}
			shellFn = func(ctx context.Context, cli client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
				log := p.OrcaLogPath()
				if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
					return nil, err
				}
				if err := os.WriteFile(log, []byte("toolbox: orca v1.4.262: start x\n"+
					`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#running"}}`+"\n"), 0o600); err != nil {
					return nil, err
				}
				return container.Shell(ctx, cli, p)
			}
			var out bytes.Buffer
			orcaCmd.SetOut(&out)
			t.Cleanup(func() { orcaCmd.SetOut(nil) })

			if err := runOrca(orcaCmd, args); err != nil {
				t.Fatalf("runOrca: %v", err)
			}
			note := "it keeps serving " + running + "; to serve " + other + ", toolbox orca stop first"
			if got := strings.Contains(out.String(), "; to serve "); got != tc.mismatch {
				t.Errorf("output %q: workspace-mismatch note = %v, want %v", out.String(), got, tc.mismatch)
			}
			if tc.mismatch && !strings.Contains(out.String(), note) {
				t.Errorf("output %q lacks %q", out.String(), note)
			}
			if strings.Contains(out.String(), "to run ") {
				t.Errorf("output %q carries a version-mismatch note", out.String())
			}
		})
	}
}

// `toolbox orca stop` with no Orca Shell succeeds quietly, safe in scripts
// (#1502 story 5); `toolbox stop <name>` keeps its "not found" warning.
func TestOrcaStopWithoutAnOrcaShellIsQuiet(t *testing.T) {
	orcaHarness(t, "", "")
	var err error
	stderr := captureCmdStderr(t, func() { err = runOrcaStop(orcaStopCmd, nil) })
	if err != nil {
		t.Fatalf("runOrcaStop = %v, want nil", err)
	}
	if strings.Contains(strings.ToLower(stderr), "not found") {
		t.Errorf("stderr %q warns about a missing Orca Shell", stderr)
	}
}

// A Detached Shell Refresh that replaces the running Orca Shell leaves the old
// server's readiness record in the shared log, then its stop line from the
// teardown, before the new server writes anything: the wait takes only what
// the new container writes, and no "already running" line describes the
// Shell that is gone.
func TestOrcaRefreshAcceptedWaitsForTheNewServerWithoutAJoinReport(t *testing.T) {
	first, _ := orcaHarness(t, "1.4.262", "toolbox: orca v1.4.262: start x\n"+
		`{"type":"orca_server_ready","runtimeId":"old-runtime","pairing":{"available":true,"url":"orca://pair#old","endpoint":"ws://127.0.0.1:6768"}}`+"\n")
	ws := sessionWorkspace(t, "src")
	orcaCmd.SetOut(&bytes.Buffer{})
	if err := runOrca(orcaCmd, []string{ws}); err != nil {
		t.Fatalf("first runOrca: %v", err)
	}
	log := (*first).OrcaLogPath()

	replaced := false
	newDockerClient = func() (client.APIClient, error) {
		return replacingDaemon{runningOrcaDaemon: runningOrcaDaemon{version: "v1.4.262", workspace: ws}, replaced: &replaced}, nil
	}
	appendLog := func(s string) error {
		f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = f.WriteString(s)
		return errors.Join(err, f.Close())
	}
	shellFn = func(context.Context, client.APIClient, *sessionplan.SessionPlan) (*reload.From, error) {
		replaced = true
		go func() {
			time.Sleep(500 * time.Millisecond) // past a poll or two of the wait
			_ = appendLog("toolbox: orca v1.4.262: start y\n" +
				`{"type":"orca_server_ready","runtimeId":"new-runtime","pairing":{"available":true,"url":"orca://pair#new","endpoint":"ws://127.0.0.1:6768"}}` + "\n")
		}()
		return nil, appendLog(orca.ExitedMarker + " with status 143\n")
	}
	var calls []string
	orcaDesktop = fakeDesktop{envs: []orca.Environment{staleShellEnv}, log: &calls}
	var out bytes.Buffer
	orcaCmd.SetOut(&out)
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{ws}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if strings.Contains(out.String(), "already running") {
		t.Errorf("output %q reports a join of the Shell it replaced", out.String())
	}
	if want := []string{"rm toolbox", "add toolbox orca://pair?code=toolbox-orca"}; !slices.Equal(calls, want) {
		t.Errorf("desktop calls %q, want %q (the new server's record)", calls, want)
	}
}

// An accepted refresh recreates the Orca Shell with the --share set it
// records, which the create records again, and says so when the flag asked
// for another.
func TestOrcaRefreshAcceptedKeepsTheRecordedShareSet(t *testing.T) {
	attached, _ := orcaHarness(t, "v1.4.262", "toolbox: orca v1.4.262: start y\n"+
		`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#new"}}`+"\n")
	ws := sessionWorkspace(t, "src")
	replaced := false
	newDockerClient = func() (client.APIClient, error) {
		return replacingDaemon{runningOrcaDaemon: runningOrcaDaemon{version: "v1.4.262", workspace: ws, labels: runplan.ShareLabels([]string{"gh"})}, replaced: &replaced}, nil
	}
	harnessShell := shellFn
	shellFn = func(ctx context.Context, cli client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
		replaced = true
		return harnessShell(ctx, cli, p)
	}
	underProfileWork(t, orcaCmd, &orcaShare, []string{"claude"})
	var out bytes.Buffer
	orcaCmd.SetOut(&out)
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{ws}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	assertKeptGh(t, *attached, out.String(), "toolbox orca stop")
	if strings.Contains(out.String(), "already running") {
		t.Errorf("output %q reports a join of the Shell it replaced", out.String())
	}
}

// assertKeptGh checks a start asking for --share claude on a Shell that
// records gh: the replacement is planned with gh, and out says so naming stop.
func assertKeptGh(t *testing.T, p *sessionplan.SessionPlan, out, stop string) {
	t.Helper()
	if p == nil {
		t.Fatal("no session planned")
	}
	if !slices.Equal(p.Share, []string{"gh"}) {
		t.Errorf("replacement planned with share %q, want the recorded [gh]", p.Share)
	}
	if want := "runs with --share gh; for --share claude, " + stop + " first"; !strings.Contains(out, want) {
		t.Errorf("output %q lacks %q", out, want)
	}
}

// The kept --share set is reported only for an Orca Shell the re-read
// confirms joined or replaced.
func TestOrcaUnreadableRereadPrintsNoShareReport(t *testing.T) {
	orcaHarness(t, "v1.4.262", "toolbox: orca v1.4.262: start x\n"+
		`{"type":"orca_server_ready","pairing":{"available":true,"url":"orca://pair#running"}}`+"\n")
	ws := sessionWorkspace(t, "src")
	ran := false
	newDockerClient = func() (client.APIClient, error) {
		return unreadableAfterDaemon{runningOrcaDaemon: runningOrcaDaemon{version: "v1.4.262", workspace: ws, labels: runplan.ShareLabels([]string{"gh"})}, sessionRan: &ran}, nil
	}
	harnessShell := shellFn
	shellFn = func(ctx context.Context, cli client.APIClient, p *sessionplan.SessionPlan) (*reload.From, error) {
		ran = true
		return harnessShell(ctx, cli, p)
	}
	underProfileWork(t, orcaCmd, &orcaShare, []string{"claude"})
	var out bytes.Buffer
	orcaCmd.SetOut(&out)
	t.Cleanup(func() { orcaCmd.SetOut(nil) })

	if err := runOrca(orcaCmd, []string{ws}); err != nil {
		t.Fatalf("runOrca: %v", err)
	}
	if strings.Contains(out.String(), "for --share") {
		t.Errorf("output %q reports a --share the re-read could not confirm kept", out.String())
	}
}
