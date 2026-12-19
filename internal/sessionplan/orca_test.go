package sessionplan_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/network"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/sessionplan"
)

// TestPlanOrcaShell pins what makes a plan the Orca Shell: the fixed name per
// Profile, Orca's port on host loopback, the env gate, Orca's data directory
// on the Orca Shell's own named volume (Orca's sockets cannot live on a Host
// Share bind), its log on the state mount, the detached create and the
// Detached Shell Refresh a join may offer.
func TestPlanOrcaShell(t *testing.T) {
	planHost, workspace := planWorkspace(t)

	for _, tc := range []struct {
		label   string
		profile *mountplan.Profile
		name    string
		volume  string
	}{
		{"no profile", nil, "toolbox-orca", "toolbox-orca-data"},
		{"profile", &mountplan.Profile{Name: "Work"}, "toolbox-orca-work", "toolbox-orca-data-work"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(),
				Workspace: workspace, Profile: tc.profile, OrcaVersion: "v1.4.262"})
			if err != nil {
				t.Fatalf("Plan: %v", err)
			}
			if !plan.RefreshOnJoin {
				t.Error("an Orca Shell plan does not offer a Detached Shell Refresh on join")
			}
			if plan.OrcaVersion != "v1.4.262" {
				t.Errorf("OrcaVersion = %q, want the version the plan runs", plan.OrcaVersion)
			}
			if plan.ContainerName != tc.name {
				t.Errorf("ContainerName = %q, want %q", plan.ContainerName, tc.name)
			}
			if !plan.Detached {
				t.Error("an Orca Shell plan is not detached")
			}
			if !plan.ProbeHostPorts {
				t.Error("an Orca Shell plan does not probe its host port before the create")
			}
			bindings := plan.PortBindings[network.MustParsePort("6768/tcp")]
			if len(bindings) != 1 || bindings[0].HostIP.String() != "127.0.0.1" || bindings[0].HostPort != "6768" {
				t.Errorf("6768/tcp bindings = %v, want 127.0.0.1:6768", bindings)
			}
			env := indexEnv(plan.Env)
			if got := env["TOOLBOX_ORCA_VERSION"]; got != "v1.4.262" {
				t.Errorf("TOOLBOX_ORCA_VERSION = %q, want v1.4.262", got)
			}
			if plan.DataVolume.Name != tc.volume {
				t.Errorf("DataVolume.Name = %q, want %q", plan.DataVolume.Name, tc.volume)
			}
			wantBind := mountplan.Bind{Source: tc.volume, Target: "/home/toolbox/.orca-data", Mode: "rw"}
			if !slices.Contains(plan.Binds, wantBind) {
				t.Errorf("Binds = %v, want the data volume bind %v", plan.Binds, wantBind)
			}
			if got := env["ORCA_USER_DATA_PATH"]; got != "/home/toolbox/.orca-data" {
				t.Errorf("ORCA_USER_DATA_PATH = %q, want the data volume's mount target", got)
			}
			if got := env["TOOLBOX_ORCA_LOG"]; got != "/home/toolbox/.toolbox-state/orca/serve.log" {
				t.Errorf("TOOLBOX_ORCA_LOG = %q, want serve.log on the state mount", got)
			}
			if want := filepath.Join(plan.StateDir, "orca", "serve.log"); plan.OrcaLogPath() != want {
				t.Errorf("OrcaLogPath = %q, want %q", plan.OrcaLogPath(), want)
			}
		})
	}
}

// TestPlanOrcaAttachOffersNoRefresh: `toolbox orca shell` opens a terminal
// in the running Orca Shell and offers nothing, as `toolbox herdr shell`.
func TestPlanOrcaAttachOffersNoRefresh(t *testing.T) {
	planHost, workspace := planWorkspace(t)
	plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: workspace,
		OrcaVersion: "v1.4.262", OrcaAttach: true})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.RefreshOnJoin || plan.Detached {
		t.Errorf("OrcaAttach plan: RefreshOnJoin %v, Detached %v; want neither", plan.RefreshOnJoin, plan.Detached)
	}
}

// TestPlanOrcaDataInitNameIsNoOrcaShellName: the data volume's initialiser
// is named in a form no Profile suffix can take (an underscore), so it never
// equals an Orca Shell's name — `toolbox-orca-data-init` is the Orca Shell of
// a Profile named data-init.
func TestPlanOrcaDataInitNameIsNoOrcaShellName(t *testing.T) {
	planHost, workspace := planWorkspace(t)
	seen := map[string]string{}
	for _, tc := range []struct {
		profile *mountplan.Profile
		init    string
	}{
		{nil, "toolbox-orca-data_init"},
		{&mountplan.Profile{Name: "data-init"}, "toolbox-orca-data-data-init_init"},
		{&mountplan.Profile{Name: "Work"}, "toolbox-orca-data-work_init"},
	} {
		plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(),
			Workspace: workspace, Profile: tc.profile, OrcaVersion: "v1.4.262"})
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if plan.DataVolume.Init != tc.init {
			t.Errorf("DataVolume.Init = %q, want %q", plan.DataVolume.Init, tc.init)
		}
		for _, name := range []string{plan.ContainerName, plan.DataVolume.Init} {
			if other, dup := seen[name]; dup {
				t.Errorf("%q names both %s and another Orca container (%s)", name, plan.ContainerName, other)
			}
			seen[name] = plan.ContainerName
		}
	}
}

// TestPlanOrdinaryShellCarriesNoOrca: adopting Orca changes nothing for an
// ordinary session — no Orca env, no Orca port, not detached.
func TestPlanOrdinaryShellCarriesNoOrca(t *testing.T) {
	planHost, workspace := planWorkspace(t)
	plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: workspace})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.Detached || plan.ProbeHostPorts {
		t.Errorf("an ordinary plan is detached (%v) or probes host ports (%v)", plan.Detached, plan.ProbeHostPorts)
	}
	for _, e := range plan.Env {
		if strings.HasPrefix(e, "TOOLBOX_ORCA_") || strings.HasPrefix(e, "ORCA_") {
			t.Errorf("ordinary plan carries Orca env %q", e)
		}
	}
	if len(plan.PortBindings) != 0 {
		t.Errorf("ordinary plan publishes %v", plan.PortBindings)
	}
	if plan.DataVolume.Name != "" || plan.OrcaVersion != "" {
		t.Errorf("ordinary plan names an Orca data volume %q or version %q", plan.DataVolume.Name, plan.OrcaVersion)
	}
	for _, b := range plan.Binds {
		if strings.Contains(b.Source, "orca") || strings.Contains(b.Target, "orca") {
			t.Errorf("ordinary plan carries Orca bind %v", b)
		}
	}
}

// TestPlanOrcaWorkspace: the dir argument wins, orca_workspace (tilde
// expanded against the declared host) fills in, and with neither the error
// names both.
func TestPlanOrcaWorkspace(t *testing.T) {
	planHost, argWorkspace := planWorkspace(t)
	keyWorkspace := planHost.Join("src")
	if err := mkdirAll(t, keyWorkspace); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.OrcaWorkspace = "~/src"

	plan, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: cfg, Workspace: argWorkspace, OrcaVersion: "v1.0.0"})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if got := indexEnv(plan.Env)["TOOLBOX_HOST_WORKSPACE"]; got != argWorkspace {
		t.Errorf("with a dir argument, workspace = %q, want %q", got, argWorkspace)
	}

	plan, err = sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: cfg, OrcaVersion: "v1.0.0"})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if got := indexEnv(plan.Env)["TOOLBOX_HOST_WORKSPACE"]; got != keyWorkspace {
		t.Errorf("from orca_workspace, workspace = %q, want %q", got, keyWorkspace)
	}

	_, err = sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), OrcaVersion: "v1.0.0"})
	if err == nil {
		t.Fatal("Plan accepted an Orca Shell with no workspace")
	}
	for _, want := range []string{"orca_workspace", "dir"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

// TestPlanOrcaRefusesHashShapedProfile: toolbox-orca-<8hex> is the workspace
// format of a directory named "orca", so that profile suffix is refused.
func TestPlanOrcaRefusesHashShapedProfile(t *testing.T) {
	planHost, workspace := planWorkspace(t)
	_, err := sessionplan.Plan(sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: workspace,
		Profile: &mountplan.Profile{Name: "deadbeef"}, OrcaVersion: "v1.0.0"})
	if err == nil || !strings.Contains(err.Error(), "deadbeef") {
		t.Fatalf("Plan with a hash-shaped profile = %v, want a refusal naming it", err)
	}
}

// TestPlanOrcaWorkspaceRefusals runs every workspace exception through both
// routes to the Orca Shell's workspace — the dir argument and orca_workspace —
// so the routes cannot drift apart (CODING_STANDARDS: two routes to one
// operation share their exceptions).
func TestPlanOrcaWorkspaceRefusals(t *testing.T) {
	planHost, _ := planWorkspace(t)
	file := planHost.Join("file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	homeLink := planHost.Join("home-link")
	if err := os.Symlink(planHost.Home, homeLink); err != nil {
		t.Fatal(err)
	}
	// Each case names the reason per route: the dir argument is taken as
	// given, orca_workspace is tilde-expanded first, so "~" is relative on the
	// one and the home on the other.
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
			"dir argument":   {sessionplan.PlanInput{Host: planHost, Cfg: testConfig(), Workspace: tc.value, OrcaVersion: "v1.0.0"}, tc.dirReason},
			"orca_workspace": {sessionplan.PlanInput{Host: planHost, Cfg: &config.Config{Shell: "zsh", OrcaWorkspace: tc.value}, OrcaVersion: "v1.0.0"}, tc.keyReason},
		}
		for route, r := range routes {
			t.Run(tc.label+"/"+route, func(t *testing.T) {
				if _, err := sessionplan.Plan(r.in); err == nil || !strings.Contains(err.Error(), r.reason) {
					t.Errorf("Plan(%q) = %v, want a refusal containing %q", tc.value, err, r.reason)
				}
			})
		}
	}
}

// TestPlanSingletonKeepsASymlinkedWorkspace: a workspace link that resolves
// beside the home, not into or above it, plans as the path the user chose,
// for both singleton Shells.
func TestPlanSingletonKeepsASymlinkedWorkspace(t *testing.T) {
	planHost, ws := planWorkspace(t)
	link := planHost.Join("ws-link")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}
	for shell, in := range map[string]sessionplan.PlanInput{
		"orca":  {Host: planHost, Cfg: testConfig(), Workspace: link, OrcaVersion: "v1.0.0"},
		"herdr": {Host: planHost, Cfg: testConfig(), Workspace: link, HerdrCore: true},
	} {
		plan, err := sessionplan.Plan(in)
		if err != nil {
			t.Fatalf("%s: Plan: %v", shell, err)
		}
		if got := indexEnv(plan.Env)["TOOLBOX_HOST_WORKSPACE"]; got != link {
			t.Errorf("%s: workspace = %q, want the link %q", shell, got, link)
		}
	}
}
