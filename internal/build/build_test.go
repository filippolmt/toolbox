package build

import (
	"archive/tar"
	"bytes"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"testing"

	"github.com/filippolmt/toolbox/internal/mountplan"
)

func TestStreamBuildOutput(t *testing.T) {
	input := `{"stream":"Step 1/5 : FROM debian:12-slim\n"}
{"stream":"Step 2/5 : RUN apt-get update\n"}
{"stream":"Successfully built abc123\n"}`

	reader := strings.NewReader(input)
	err := streamBuildOutput(reader)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestStreamBuildOutputError(t *testing.T) {
	input := `{"stream":"Step 1/5 : FROM debian:12-slim\n"}
{"error":"some build error occurred"}`

	reader := strings.NewReader(input)
	err := streamBuildOutput(reader)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "some build error occurred") {
		t.Fatalf("expected error message to contain 'some build error occurred', got: %v", err)
	}
}

// TestTarEmbeddedContext verifies the tar produced from the embedded assets
// contains the Dockerfile and companion scripts at the root (so `COPY
// zshrc.sh …` resolves) and that init.d/ is the only allowed nesting level.
func TestTarEmbeddedContext(t *testing.T) {
	r, err := tarEmbeddedContext()
	if err != nil {
		t.Fatalf("tarEmbeddedContext: %v", err)
	}

	tr := tar.NewReader(r)
	got := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar read: %v", err)
		}
		if strings.Contains(h.Name, "/") && !strings.HasPrefix(h.Name, "init.d/") && !strings.HasPrefix(h.Name, "bin/") && !strings.HasPrefix(h.Name, "guardrails/") {
			t.Errorf("unexpected nested path in tar: %q — only init.d/*, bin/* and guardrails/* may be nested", h.Name)
		}
		got[h.Name] = true
	}

	for _, want := range []string{"Dockerfile", "entrypoint.sh", "zshrc.sh", "statusline-command.sh", "ssh_config.toolbox", "agent-instructions.md", "pi-agent-instructions.ts", "worktrunk.toml", "guardrails/main.go", "guardrails/push.go", "guardrails/shell.go", "guardrails/agent-guardrails.ts"} {
		if !got[want] {
			t.Errorf("tar missing entry %q (got %v)", want, got)
		}
	}
}

// TestEmbedAssetsContainsInitDDir asserts the //go:embed directive ships
// the init.d/ subtree. Without the bare-directory pattern the per-tool
// scripts would never reach the build-context tar.
func TestEmbedAssetsContainsInitDDir(t *testing.T) {
	entries, err := fs.ReadDir(Assets, AssetDir+"/init.d")
	if err != nil {
		t.Fatalf("ReadDir init.d: %v", err)
	}
	if len(entries) < 5 {
		t.Fatalf("init.d/ has %d entries, want >= 5 (10-remove-rtk.sh, 20-cf.sh, 35-statusline.sh, 40-playwright-cli.sh, 50-mcp-plugins.sh)", len(entries))
	}
}

// TestTarEmbeddedContextShipsInitDDir asserts the build-context tar ships
// init.d/<name>.sh entries with header.Mode == 0755. embed.FS strips
// executable bits to 0444; tarEmbeddedContext compensates so the COPY
// arrives executable even if the downstream chmod -R 0755 is removed.
func TestTarEmbeddedContextShipsInitDDir(t *testing.T) {
	r, err := tarEmbeddedContext()
	if err != nil {
		t.Fatalf("tarEmbeddedContext: %v", err)
	}
	tr := tar.NewReader(r)
	found := map[string]int64{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next: %v", err)
		}
		if strings.HasPrefix(h.Name, "init.d/") {
			found[h.Name] = h.Mode
		}
	}
	want := []string{
		"init.d/10-remove-rtk.sh",
		"init.d/20-cf.sh",
		"init.d/35-statusline.sh",
		"init.d/40-playwright-cli.sh",
		"init.d/50-mcp-plugins.sh",
	}
	for _, n := range want {
		mode, ok := found[n]
		if !ok {
			t.Errorf("tar missing %s", n)
			continue
		}
		if mode != 0o755 {
			t.Errorf("%s mode=%o, want 0755 (research hazard #2: embed.FS strips exec bits to 0444)", n, mode)
		}
	}
}

// TestMergeBuildArgsInjectsTargetArch protects against a regression the
// real Docker build surfaced: the classic Docker builder (what the Go SDK
// uses) does not auto-populate TARGETARCH like BuildKit does, so every
// `${TARGETARCH}` reference in the Dockerfile would expand to empty.
func TestMergeBuildArgsInjectsTargetArch(t *testing.T) {
	out := mergeBuildArgs(nil)
	v, ok := out["TARGETARCH"]
	if !ok {
		t.Fatal("mergeBuildArgs must always emit TARGETARCH")
	}
	if v == nil || *v != runtime.GOARCH {
		t.Errorf("TARGETARCH = %v, want pointer to %q", v, runtime.GOARCH)
	}
}

// TestMergeBuildArgsInjectsGoVersion locks in that the runtime image's Go is
// pinned to the toolchain that compiled the CLI (go.mod single source of
// truth), so it never drifts from the build/test container.
func TestMergeBuildArgsInjectsGoVersion(t *testing.T) {
	want := goVersion(runtime.Version())
	out := mergeBuildArgs(nil)
	v, ok := out["GO_VERSION"]
	if want == "" {
		// devel toolchain: nothing to inject, Dockerfile default applies.
		if ok {
			t.Errorf("GO_VERSION should be omitted for devel runtime %q, got %v", runtime.Version(), *v)
		}
		return
	}
	if !ok || v == nil || *v != want {
		t.Errorf("GO_VERSION = %v, want pointer to %q (from %q)", v, want, runtime.Version())
	}
}

func TestGoVersion(t *testing.T) {
	cases := map[string]string{
		"go1.26.4":              "1.26.4",
		"go1.27":                "1.27",
		"devel go1.27-abc123":   "",
		"go1.26.4 X:fieldtrack": "",
		"":                      "",
	}
	for in, want := range cases {
		if got := goVersion(in); got != want {
			t.Errorf("goVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergeBuildArgsPreservesCaller(t *testing.T) {
	disabled := "false"
	out := mergeBuildArgs(map[string]*string{"INSTALL_GCLOUD": &disabled})
	v, ok := out["INSTALL_GCLOUD"]
	if !ok || v == nil || *v != "false" {
		t.Errorf("caller INSTALL_GCLOUD lost during merge: %v", v)
	}
	if _, ok := out["TARGETARCH"]; !ok {
		t.Error("TARGETARCH should still be injected alongside caller args")
	}
}

func TestMergeBuildArgsCallerWinsOverride(t *testing.T) {
	// A caller explicitly setting TARGETARCH (e.g. cross-build scenarios)
	// must be honoured. The injected host arch is just a fallback.
	custom := "amd64"
	out := mergeBuildArgs(map[string]*string{"TARGETARCH": &custom})
	if v := out["TARGETARCH"]; v == nil || *v != "amd64" {
		t.Errorf("caller-provided TARGETARCH was overwritten: %v", v)
	}
}

// TestDockerfilePreCreatesMountParents enforces that every parent dir of a
// DefaultMounts target under /home/toolbox/ is pre-created by the Dockerfile.
// When Docker auto-creates a mount-target parent at runtime it owns it as
// root:root 0755 — locking out the non-root runtime user and breaking tools
// that write siblings (e.g. helm under ~/.config, starship under ~/.cache).
// The fix lives in Dockerfile Layer 21; this test catches the case where a
// new default mount introduces a parent the Dockerfile has forgotten to list.
func TestDockerfilePreCreatesMountParents(t *testing.T) {
	data, err := fs.ReadFile(Assets, AssetDir+"/Dockerfile")
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	content := string(data)

	for _, parent := range mountplan.ParentDirs(mountplan.Defaults()) {
		if !strings.Contains(content, parent) {
			t.Errorf("Dockerfile must pre-create %q (parent of a DefaultMounts target; otherwise Docker creates it as root:root 0755 at runtime)", parent)
		}
	}
}

func TestAssets_IncludesBrowserBridgeWrapper(t *testing.T) {
	b, err := Assets.ReadFile("assets/bin/xdg-open")
	if err != nil {
		t.Fatalf("read embedded wrapper: %v", err)
	}
	if !bytes.HasPrefix(b, []byte("#!/bin/sh")) {
		t.Errorf("wrapper missing shebang: %q", b[:min(20, len(b))])
	}
}
