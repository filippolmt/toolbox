package sessionplan

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/filippolmt/toolbox/internal/config"
	"github.com/filippolmt/toolbox/internal/mountplan"
	"github.com/filippolmt/toolbox/internal/workspace"
)

// Singleton Shell: a Detached Shell kept one per host and Profile under a
// fixed name, with its own data volume (the Orca Shell). The parts below are
// what such a Shell shares; its name and wording are the caller's.

// workspaceHash is the shape of ContainerNameFor's hash suffix.
var workspaceHash = fmt.Sprintf(`[a-f0-9]{%d}`, WorkspaceHashLen)

var (
	hashShapedRe = regexp.MustCompile(`^` + workspaceHash + `$`)
	// workspaceHashTailRe matches the -<8hex> every workspace container name
	// ends in.
	workspaceHashTailRe = regexp.MustCompile(`-` + workspaceHash + `$`)
)

// singletonNameSet is every name a singleton Shell owns, from one profile check.
type singletonNameSet struct {
	container string
	// volume is the data volume: `toolbox-<base>-data`, or
	// `toolbox-<base>-data-<profile>`, so each Profile keeps its own state.
	// It outlives the container.
	volume string
	// init is the volume's initialiser container, `<volume>_init`. The
	// underscore is what no sanitized Profile suffix holds, so it never
	// equals a singleton Shell's name (`toolbox-<base>-data-init` is the
	// Shell of a Profile named data-init).
	init string
	// migrate is the copier that moves a retired volume onto its bind,
	// `<volume>_migrate`, underscored for the same reason.
	migrate string
}

// singletonNames names the Shell `toolbox-<base>`, or `toolbox-<base>-<profile>`.
// A profile suffix shaped like the workspace hash is refused:
// `toolbox-<base>-<8hex>` is the workspace container of a directory named
// <base>.
func singletonNames(shell config.SingletonShell, profile *mountplan.Profile) (singletonNameSet, error) {
	suffix := ""
	if pn := mountplan.ProfileName(profile); pn != "" {
		suffix = SanitizeShellName(pn)
		if suffix == "" || hashShapedRe.MatchString(suffix) {
			return singletonNameSet{}, fmt.Errorf("profile %q cannot name %s: it is empty once sanitized or shaped like a workspace hash; pick a different profile name", pn, shell.Article+" "+shell.Label)
		}
		suffix = "-" + suffix
	}
	volume := ContainerNamePrefix + shell.Base + "-data" + suffix
	return singletonNameSet{container: ContainerNamePrefix + shell.Base + suffix, volume: volume, init: volume + "_init", migrate: volume + "_migrate"}, nil
}

// singletonWorkspace is the dir argument when given, else the configured key
// expanded against the declared host's home. Both routes pass the one check:
// a colon-free absolute path to an existing directory that, symlinks
// resolved, neither is nor contains the home (the Shell would mount the whole
// host home). The path returned keeps its symlinks. configured is the value
// of shell's workspace key.
func singletonWorkspace(in PlanInput, shell config.SingletonShell, configured string) (string, error) {
	command := shell.Command
	raw := in.Workspace
	if raw == "" {
		if configured == "" {
			return "", errors.New(command + " has no workspace: set " + shell.Key + " in ~/.toolbox.yaml or pass a dir argument")
		}
		raw = in.Host.Expand(configured)
	}
	ws, err := workspace.ResolveExplicit(raw)
	if err != nil {
		return "", fmt.Errorf("%s workspace: %w", command, err)
	}
	if rel, err := filepath.Rel(resolvedPath(ws), resolvedPath(in.Host.Home)); err == nil && filepath.IsLocal(rel) {
		return "", fmt.Errorf("%s workspace %s is or contains the home directory: it would mount the whole host home into %s; name the directory that holds your repositories", command, ws, "the "+shell.Label)
	}
	return ws, nil
}

// SameWorkspace reports whether two host workspaces are one directory once
// symlinks are resolved: a join through a link to the running Shell's
// workspace is no mismatch.
func SameWorkspace(a, b string) bool {
	return resolvedPath(a) == resolvedPath(b)
}

// resolvedPath is p with its symlinks resolved, else p cleaned. The plan
// keeps p: the mount source stays the path the user chose.
func resolvedPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// DataVolume is a singleton Shell's data volume: a Docker volume that outlives
// the container, owned by the session user before any session binds it.
type DataVolume struct {
	// Name is the volume, Init its initialiser container (see singletonNameSet).
	Name, Init string
	// Target is where the Shell mounts it.
	Target string
	// Label names it in progress lines and errors.
	Label string
}

// VolumeMigration is a retired data volume whose content the container edge
// copies onto the bind that replaced it, removing the volume only once the
// copy succeeded.
type VolumeMigration struct {
	// Volume is the retired volume.
	Volume string
	// Container is the one-shot copier (see singletonNameSet).
	Container string
	// Source is the replacing bind's host path.
	Source string
}

// singleton is what an Orca or Herdr Core Shell input fixes before the Mount
// Plan: its container name and where its state lives. Zero for an ordinary
// session.
type singleton struct {
	container string
	// volume is the Orca Shell's data volume.
	volume DataVolume
	// herdr is the Herdr Core Shell's state.
	herdr herdrCoreState
	// requested is the workspace the command asked for, when it is not the
	// one planned (a running Herdr Core Shell keeps its own).
	requested string
}

func (n singletonNameSet) with(target, label string) singleton {
	return singleton{container: n.container, volume: DataVolume{Name: n.volume, Init: n.init, Target: target, Label: label}}
}

// singletonInputs resolves what an Orca or Herdr Core Shell input fixes before
// the Mount Plan: its names, its workspace, and the Orca Shell's port.
func singletonInputs(in *PlanInput) (singleton, error) {
	switch {
	case in.OrcaVersion != "":
		n, err := orcaNames(in.Profile)
		if err != nil {
			return singleton{}, err
		}
		if in.Workspace, err = orcaWorkspace(*in); err != nil {
			return singleton{}, err
		}
		in.Ports = append(slices.Clone(in.Ports), defaultHostIP.String()+":"+OrcaPort+":"+OrcaPort)
		return n.with(OrcaDataTarget, "Orca data volume"), nil
	case in.HerdrCore:
		n, err := herdrCoreNames(in.Profile)
		if err != nil {
			return singleton{}, err
		}
		var requested string
		if in.Workspace, requested, err = herdrCoreWorkspaces(*in); err != nil {
			return singleton{}, err
		}
		return singleton{
			container: n.container,
			herdr:     herdrCoreState{mount: herdrCoreStateMount, retired: n.volume, copier: n.migrate},
			requested: requested,
		}, nil
	}
	return singleton{}, nil
}

// herdrCoreState is where a Herdr Core Shell keeps herdr-core's state: the
// bind (a mountplan session mount), and the names of the retired volume and
// the copier that moves it onto that bind. Zero for every other session.
type herdrCoreState struct {
	mount           config.Mount
	retired, copier string
}

// migrationTo is the move of the retired volume onto source, the bind's
// resolved host path.
func (h herdrCoreState) migrationTo(source string) VolumeMigration {
	return VolumeMigration{Volume: h.retired, Container: h.copier, Source: source}
}

// sessionMounts is what the Shell asks the Mount Plan for beyond the defaults.
func (s singleton) sessionMounts() []config.Mount {
	if s.herdr.mount.Target == "" {
		return nil
	}
	return []config.Mount{s.herdr.mount}
}
