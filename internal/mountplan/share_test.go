package mountplan

import (
	"slices"
	"strings"
	"testing"

	"github.com/filippolmt/toolbox/internal/bridge"
	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/proximo"
)

// TestMergeShareKeepsToolOnHostRoot: under a profile, a --share token keeps
// that tool's mount on the shared ~/.toolbox/ source while the rest are
// retargeted into the profile.
func TestMergeShareKeepsToolOnHostRoot(t *testing.T) {
	merged, err := Merge(testHost(t), &config.Config{}, &Profile{Name: "work", Share: []string{"gh"}}, proximo.Gate{})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}

	if got := findMount(merged, "gh").Source; got != "~/.toolbox/gh" {
		t.Errorf("shared gh Source = %q, want %q (kept on host root)", got, "~/.toolbox/gh")
	}
	if got := findMount(merged, "claude").Source; got != "~/.toolbox/profiles/work/.claude" {
		t.Errorf("unshared claude Source = %q, want %q (retargeted)", got, "~/.toolbox/profiles/work/.claude")
	}
}

// TestMergeSharePrefixCoversSplitMounts: a single token covers a tool whose
// state splits across sibling mounts (cf → cf-auth/cf-config).
func TestMergeSharePrefixCoversSplitMounts(t *testing.T) {
	merged, err := Merge(testHost(t), &config.Config{}, &Profile{Name: "work", Share: []string{"cf"}}, proximo.Gate{})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}

	for _, name := range []string{"cf-auth", "cf-config"} {
		got := findMount(merged, name).Source
		if !strings.HasPrefix(got, "~/.toolbox/") || strings.Contains(got, "profiles/") {
			t.Errorf("shared %q Source = %q, want kept on host ~/.toolbox/ root", name, got)
		}
	}
}

// bridgeMounts are the defaults the bridge daemon's host dir backs, by the
// source each must keep under any retarget.
var bridgeMounts = map[string]string{
	"bridge":        "~/" + bridge.HostDir,
	"bridge-legacy": "~/" + bridge.HostDir,
	"bridge-run":    "~/" + bridge.HostRunDir,
}

// TestMergeKeepsBridgeOnHostRoot: neither a profile nor a config-level
// mounts_root moves the bridge mounts — the daemon writes its token and socket
// under ~/.toolbox whatever the root, so a retargeted bind would come up empty.
func TestMergeKeepsBridgeOnHostRoot(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     config.Config
		profile *Profile
		claude  string
	}{
		{"profile", config.Config{}, &Profile{Name: "work"}, "~/.toolbox/profiles/work/.claude"},
		{"mounts_root", config.Config{MountsRoot: "~/.toolbox/profiles/client-a"}, nil, "~/.toolbox/profiles/client-a/.claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			merged, err := Merge(testHost(t), &tc.cfg, tc.profile, proximo.Gate{})
			if err != nil {
				t.Fatalf("Merge: %v", err)
			}
			for name, want := range bridgeMounts {
				if got := findMount(merged, name).Source; got != want {
					t.Errorf("bridge mount %q Source = %q, want %q (kept on host root)", name, got, want)
				}
			}
			if got := findMount(merged, "claude").Source; got != tc.claude {
				t.Errorf("claude Source = %q, want %q (retargeted)", got, tc.claude)
			}
		})
	}
}

// TestMergeShareUnknownErrors: a --share token matching no shareable mount
// fails loudly rather than silently isolating everything.
func TestMergeShareUnknownErrors(t *testing.T) {
	if _, err := Merge(testHost(t), &config.Config{}, &Profile{Name: "work", Share: []string{"ghh"}}, proximo.Gate{}); err == nil {
		t.Fatal("Merge with unknown --share token: want error, got nil")
	}
}

// TestMergeShareSSHNotSelectable: ssh/gitconfig are host-symlinked identity
// mounts, never selectable via --share.
func TestMergeShareSSHNotSelectable(t *testing.T) {
	for _, name := range []string{"ssh", "gitconfig"} {
		if _, err := Merge(testHost(t), &config.Config{}, &Profile{Name: "work", Share: []string{name}}, proximo.Gate{}); err == nil {
			t.Errorf("Merge with --share %q: want error (not shareable), got nil", name)
		}
	}
}

// TestMergeProfileSSHStaysHostSymlink: under a profile, ssh/gitconfig keep
// their host SymlinkFrom target even though the source path is retargeted — so
// git/SSH identity stays shared with the host.
func TestMergeProfileSSHStaysHostSymlink(t *testing.T) {
	merged, err := Merge(testHost(t), &config.Config{}, &Profile{Name: "work"}, proximo.Gate{})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}

	if got := findMount(merged, "ssh").SymlinkFrom; got != "~/.ssh" {
		t.Errorf("ssh SymlinkFrom = %q, want %q (host-shared under profile)", got, "~/.ssh")
	}
	if got := findMount(merged, "gitconfig").SymlinkFrom; got != "~/.gitconfig" {
		t.Errorf("gitconfig SymlinkFrom = %q, want %q (host-shared under profile)", got, "~/.gitconfig")
	}
}

// TestMergeProfileOverridesMountsRoot: a profile wins over a config-level
// mounts_root for the invocation.
func TestMergeProfileOverridesMountsRoot(t *testing.T) {
	cfg := config.Config{MountsRoot: "~/other-toolbox"}

	merged, err := Merge(testHost(t), &cfg, &Profile{Name: "work"}, proximo.Gate{})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}

	if got := findMount(merged, "claude").Source; got != "~/.toolbox/profiles/work/.claude" {
		t.Errorf("claude Source = %q, want profile root to win over config mounts_root", got)
	}
}

// TestMergeShareEmptyTokenErrors: an empty --share token (e.g. `--share a,,b`)
// is rejected explicitly, not silently ignored.
func TestMergeShareEmptyTokenErrors(t *testing.T) {
	if _, err := Merge(testHost(t), &config.Config{}, &Profile{Name: "work", Share: []string{""}}, proximo.Gate{}); err == nil {
		t.Fatal("Merge with empty --share token: want error, got nil")
	}
}

// TestContainerDiscriminator: distinct profiles, and distinct --share sets
// within a profile, yield distinct discriminators; token order does not matter;
// nil is empty.
func TestContainerDiscriminator(t *testing.T) {
	if got := ContainerDiscriminator(nil); got != "" {
		t.Errorf("nil discriminator = %q, want empty", got)
	}
	work := ContainerDiscriminator(&Profile{Name: "work"})
	personal := ContainerDiscriminator(&Profile{Name: "personal"})
	if work == personal {
		t.Errorf("distinct profiles share a discriminator: %q", work)
	}
	shareGH := ContainerDiscriminator(&Profile{Name: "work", Share: []string{"gh"}})
	if shareGH == work {
		t.Errorf("--share change did not alter discriminator: %q", shareGH)
	}
	a := ContainerDiscriminator(&Profile{Name: "work", Share: []string{"gh", "docker"}})
	b := ContainerDiscriminator(&Profile{Name: "work", Share: []string{"docker", "gh"}})
	if a != b {
		t.Errorf("share order changed discriminator: %q != %q", a, b)
	}
}

// TestNewProfile: the constructor owns name validation (trust boundary), so a
// bad name can never reach Root() as a path.
func TestNewProfile(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "../escape"} {
		if _, err := NewProfile(bad, nil); err == nil {
			t.Errorf("NewProfile(%q): want error, got nil", bad)
		}
	}
	p, err := NewProfile("work", []string{"gh"})
	if err != nil {
		t.Fatalf("NewProfile(work): %v", err)
	}
	if p.Root() != "~/.toolbox/profiles/work" {
		t.Errorf("Root() = %q, want %q", p.Root(), "~/.toolbox/profiles/work")
	}
}

// TestProfileHostSharedWarnings: a custom ~/.toolbox/ user mount is not
// auto-isolated by a profile and is surfaced as a warning; toolbox-managed
// defaults (retargeted), ssh symlinks, and bridge are not warned about.
func TestProfileHostSharedWarnings(t *testing.T) {
	cfg := config.Config{Mounts: []config.Mount{
		{Name: "custom", Source: "~/.toolbox/custom", Target: "/home/toolbox/.custom"},
	}}
	p := &Profile{Name: "work"}

	merged, err := Merge(testHost(t), &cfg, p, proximo.Gate{})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}

	w := profileHostSharedWarnings(merged, p)
	if len(w) != 1 || !strings.Contains(w[0], `"custom"`) {
		t.Fatalf("warnings = %v, want exactly one mentioning custom", w)
	}

	// nil profile → no warnings.
	if got := profileHostSharedWarnings(merged, nil); got != nil {
		t.Errorf("nil profile warnings = %v, want nil", got)
	}
}

func TestShareCovers(t *testing.T) {
	cases := []struct {
		shared []string
		name   string
		want   bool
	}{
		{[]string{"gh"}, "gh", true},
		{[]string{"cf"}, "cf-auth", true},
		{[]string{"cf"}, "cf-config", true},
		{[]string{"gh"}, "ghost", false}, // prefix match requires a '-' boundary
		{[]string{"gh"}, "claude", false},
		{nil, "gh", false},
	}
	for _, c := range cases {
		if got := shareCovers(c.shared, c.name); got != c.want {
			t.Errorf("shareCovers(%v, %q) = %v, want %v", c.shared, c.name, got, c.want)
		}
	}
}

// CanonicalShare spells a --share set one way, without the tokens that change
// no bind, so SameShare tells sets apart only by the binds they keep shared.
func TestCanonicalShareDropsTokensThatChangeNoBind(t *testing.T) {
	got := CanonicalShare([]string{"gh", "", "bridge", "rtk", "rtk-data", "claude", "gh"})
	if want := []string{"claude", "gh"}; !slices.Equal(got, want) {
		t.Errorf("CanonicalShare = %q, want %q", got, want)
	}
	if !SameShare([]string{"bridge", "gh"}, []string{"gh", ""}) {
		t.Error("SameShare tells apart two sets that keep the same binds shared")
	}
	if SameShare([]string{"gh"}, []string{"claude"}) {
		t.Error("SameShare calls two different sets the same")
	}
}
