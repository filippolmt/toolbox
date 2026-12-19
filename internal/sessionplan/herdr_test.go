package sessionplan_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

// TestPlanHerdrCoreShell pins what makes a plan the Herdr Core Shell: the
// fixed name per Profile, herdr-core's state on a bind under the Profile's
// mounts root, its sockets on a per-container runtime dir (a Host Share bind
// cannot hold one), the retired state volume named for migration, and the
// detached create.
func TestPlanHerdrCoreShell(t *testing.T) {
	planHost, workspace := planWorkspace(t)

	for _, tc := range []struct {
		label   string
		profile *mountplan.Profile
		name    string
		volume  string
		state   string
		machine string
	}{
		{"no profile", nil, "toolbox-herdr", "toolbox-herdr-data", ".toolbox/herdr-core", "toolbox"},
		{"profile", &mountplan.Profile{Name: "Work"}, "toolbox-herdr-work", "toolbox-herdr-data-work", ".toolbox/profiles/Work/herdr-core", "toolbox-work"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(),
				Workspace: workspace, Profile: tc.profile, HerdrCore: true})
			if err != nil {
				t.Fatalf("Plan: %v", err)
			}
			if plan.ContainerName != tc.name {
				t.Errorf("ContainerName = %q, want %q", plan.ContainerName, tc.name)
			}
			if !plan.Detached {
				t.Error("a Herdr Core Shell plan is not detached")
			}
			if !plan.RefreshOnJoin {
				t.Error("toolbox herdr's plan does not offer a Detached Shell Refresh on join")
			}
			if plan.DataVolume != (sessionplan.DataVolume{}) {
				t.Errorf("DataVolume = %+v, want none: herdr-core's state is a bind", plan.DataVolume)
			}
			state, err := filepath.EvalSymlinks(planHost.Join(tc.state))
			if err != nil {
				t.Fatalf("state dir not created: %v", err)
			}
			wantBind := mountplan.Bind{Source: state, Target: "/home/toolbox/.local/state/herdr-core", Mode: "rw"}
			if !slices.Contains(plan.Binds, wantBind) {
				t.Errorf("Binds = %v, want the state bind %v", plan.Binds, wantBind)
			}
			if plan.RuntimeDir == "" || indexEnv(plan.Env)["XDG_RUNTIME_DIR"] != plan.RuntimeDir {
				t.Errorf("RuntimeDir = %q, XDG_RUNTIME_DIR = %q; want one runtime dir for herdr-core's sockets",
					plan.RuntimeDir, indexEnv(plan.Env)["XDG_RUNTIME_DIR"])
			}
			wantMigration := sessionplan.VolumeMigration{Volume: tc.volume, Container: tc.volume + "_migrate", Source: state}
			if plan.Migration != wantMigration {
				t.Errorf("Migration = %+v, want %+v", plan.Migration, wantMigration)
			}
			if got := indexEnv(plan.Env)["TOOLBOX_HOST_WORKSPACE"]; got != workspace {
				t.Errorf("workspace = %q, want the dir argument %q", got, workspace)
			}
			// The Host Terminal Relay's return address: hc-host signs a send
			// with the machine the host's hc reaches this Shell as.
			if got := indexEnv(plan.Env)[sessionplan.HerdrMachineEnv]; got != tc.machine {
				t.Errorf("%s = %q, want %q", sessionplan.HerdrMachineEnv, got, tc.machine)
			}
		})
	}
}

// TestPlanHerdrAttachOffersNoRefresh: `toolbox herdr shell` registers no
// machine, so a recreate on its way in would cut herdr.app off the Shell.
func TestPlanHerdrAttachOffersNoRefresh(t *testing.T) {
	planHost, workspace := planWorkspace(t)
	plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: workspace,
		HerdrCore: true, HerdrAttach: true})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.RefreshOnJoin || plan.Detached {
		t.Errorf("HerdrAttach plan: RefreshOnJoin %v, Detached %v; want neither", plan.RefreshOnJoin, plan.Detached)
	}
}

// TestPlanHerdrCoreKeepsTheRunningShellsWorkspace: a running Shell's own
// workspace is the one planned, whatever the command requested, so neither a
// join nor a Detached Shell Refresh retargets it; the request is still checked
// and kept for the mismatch report.
func TestPlanHerdrCoreKeepsTheRunningShellsWorkspace(t *testing.T) {
	planHost, running := planWorkspace(t)
	other := planHost.Join("other")
	if err := mkdirAll(t, other); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ label, dir, wantRequested string }{
		{"no request", "", running},
		{"same request", running, running},
		{"other request", other, other},
	} {
		plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: tc.dir,
			HerdrCore: true, HerdrRunning: running})
		if err != nil {
			t.Fatalf("%s: Plan: %v", tc.label, err)
		}
		if got := indexEnv(plan.Env)["TOOLBOX_HOST_WORKSPACE"]; got != running {
			t.Errorf("%s: workspace = %q, want the running Shell's %q", tc.label, got, running)
		}
		if plan.RequestedWorkspace != tc.wantRequested {
			t.Errorf("%s: RequestedWorkspace = %q, want %q", tc.label, plan.RequestedWorkspace, tc.wantRequested)
		}
	}
	if _, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: "relative",
		HerdrCore: true, HerdrRunning: running}); err == nil {
		t.Error("Plan accepted a relative requested workspace because a Shell is running")
	}
}

// TestPlanOrdinaryShellCarriesNoHerdrCore: an ordinary session has no
// herdr-core state bind, runtime dir or migration, and is not detached.
func TestPlanOrdinaryShellCarriesNoHerdrCore(t *testing.T) {
	planHost, workspace := planWorkspace(t)
	plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: workspace})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.Detached || plan.DataVolume != (sessionplan.DataVolume{}) || plan.RuntimeDir != "" || plan.Migration != (sessionplan.VolumeMigration{}) {
		t.Errorf("ordinary plan: detached %v, volume %+v, runtime dir %q, migration %+v", plan.Detached, plan.DataVolume, plan.RuntimeDir, plan.Migration)
	}
	if v, ok := indexEnv(plan.Env)["XDG_RUNTIME_DIR"]; ok {
		t.Errorf("ordinary plan sets XDG_RUNTIME_DIR=%q with no runtime dir behind it", v)
	}
	if v, ok := indexEnv(plan.Env)[sessionplan.HerdrMachineEnv]; ok {
		t.Errorf("ordinary plan sets %s=%q: hc-host would sign sends no reply can reach", sessionplan.HerdrMachineEnv, v)
	}
	for _, b := range plan.Binds {
		if strings.Contains(b.Source, "herdr-core") || strings.Contains(b.Target, "herdr-core") || strings.HasPrefix(b.Source, "toolbox-herdr") {
			t.Errorf("ordinary plan carries herdr-core bind %v", b)
		}
	}
}

// TestPlanHerdrCoreRefusesHashShapedProfile: toolbox-herdr-<8hex> is the
// workspace format of a directory named "herdr", so that suffix is refused.
func TestPlanHerdrCoreRefusesHashShapedProfile(t *testing.T) {
	planHost, workspace := planWorkspace(t)
	_, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: workspace,
		Profile: &mountplan.Profile{Name: "deadbeef"}, HerdrCore: true})
	if err == nil || !strings.Contains(err.Error(), "deadbeef") || !strings.Contains(err.Error(), "Herdr Core Shell") {
		t.Fatalf("Plan with a hash-shaped profile = %v, want a refusal naming it and the Herdr Core Shell", err)
	}
}

// TestPlanHerdrCoreWorkspace: the dir argument wins, herdr_workspace (tilde
// expanded against the declared host) fills in, and with neither the error
// names both remedies. The running Shell's own workspace reaches the plan as
// HerdrRunning (TestPlanHerdrCoreKeepsTheRunningShellsWorkspace; cmd:
// TestHerdrJoinsARunningShellOnItsWorkspace).
func TestPlanHerdrCoreWorkspace(t *testing.T) {
	planHost, argWorkspace := planWorkspace(t)
	keyWorkspace := planHost.Join("src")
	if err := mkdirAll(t, keyWorkspace); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.HerdrWorkspace = "~/src"

	for _, tc := range []struct{ label, dir, want string }{
		{"dir argument", argWorkspace, argWorkspace},
		{"herdr_workspace", "", keyWorkspace},
	} {
		plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: cfg, Workspace: tc.dir, HerdrCore: true})
		if err != nil {
			t.Fatalf("%s: Plan: %v", tc.label, err)
		}
		if got := indexEnv(plan.Env)["TOOLBOX_HOST_WORKSPACE"]; got != tc.want {
			t.Errorf("%s: workspace = %q, want %q", tc.label, got, tc.want)
		}
	}

	_, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), HerdrCore: true})
	if err == nil {
		t.Fatal("Plan accepted a Herdr Core Shell with no workspace")
	}
	for _, want := range []string{"herdr_workspace", "dir argument"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

// TestPlanHerdrCoreWorkspaceRefusals runs every workspace exception through
// both routes to the Herdr Core Shell's workspace, the dir argument and
// herdr_workspace, so the routes share their exceptions.
func TestPlanHerdrCoreWorkspaceRefusals(t *testing.T) {
	planHost, _ := planWorkspace(t)
	file := planHost.Join("file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	homeLink := planHost.Join("home-link")
	if err := os.Symlink(planHost.Home, homeLink); err != nil {
		t.Fatal(err)
	}
	const (
		colon    = "contains ':'"
		relative = "is not absolute"
		missing  = "no such file or directory"
		notDir   = "is not a directory"
		home     = "is or contains the home directory"
	)
	for _, tc := range []struct{ label, value, dirReason, keyReason string }{
		{"colon", planHost.Join("a:b"), colon, colon},
		{"relative", "src", relative, relative},
		{"missing", planHost.Join("missing"), missing, missing},
		{"not a directory", file, notDir, notDir},
		{"bare tilde", "~", relative, home},
		{"tilde slash", "~/", relative, home},
		{"home", planHost.Home, home, home},
		{"home with trailing slash", planHost.Home + "/", home, home},
		{"symlink to the home", homeLink, home, home},
		{"ancestor of the home", filepath.Dir(planHost.Home), home, home},
		{"root", "/", home, home},
	} {
		routes := map[string]struct {
			in     sessionplan.PlanInput
			reason string
		}{
			"dir argument":    {sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: tc.value, HerdrCore: true}, tc.dirReason},
			"herdr_workspace": {sessionplan.PlanInput{Host: planHost, Cfg: &config.Config{Shell: "zsh", HerdrWorkspace: tc.value}, HerdrCore: true}, tc.keyReason},
		}
		for route, r := range routes {
			t.Run(tc.label+"/"+route, func(t *testing.T) {
				_, err := sessionplan.Plan(r.in)
				if err == nil || !strings.Contains(err.Error(), r.reason) || !strings.Contains(err.Error(), "toolbox herdr") {
					t.Errorf("Plan(%q) = %v, want a toolbox herdr refusal containing %q", tc.value, err, r.reason)
				}
			})
		}
	}
}

func TestHerdrMachineNameFollowsTheProfile(t *testing.T) {
	for container, want := range map[string]string{"toolbox-herdr": "toolbox", "toolbox-herdr-work": "toolbox-work"} {
		if got := sessionplan.HerdrMachineName(container); got != want {
			t.Errorf("HerdrMachineName(%q) = %q, want %q", container, got, want)
		}
	}
}
