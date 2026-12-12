package orca

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// BundleID is the Orca desktop app's macOS bundle identifier (appId in
// stablyai/orca config/electron-builder.config.cjs).
const BundleID = "com.stablyai.orca"

// defaultApp is where the dmg and the Homebrew cask install the app.
const defaultApp = "/Applications/Orca.app"

// HostDesktop returns the Orca desktop app of the machine the CLI runs on.
// shortcut: only macOS is looked up; Linux desktop builds read as no app, so
// --version is needed there. Add a Linux lookup when someone asks for it.
func HostDesktop() Desktop {
	if runtime.GOOS != "darwin" {
		return noDesktop{}
	}
	return MacDesktop{Run: func(name string, args ...string) ([]byte, error) {
		// name is plutil, mdfind, open, orca on PATH, or a bundled CLI under an
		// absolute .app path spotlightApps accepted; args are literals, the
		// toolbox-* environment name, and a link checkPairingURL proved starts
		// with orca://, so no value becomes an option.
		return exec.Command(name, args...).Output() //nolint:gosec // executables and the link are validated by spotlightApps and checkPairingURL (comment above)
	}}
}

type noDesktop struct{}

func (noDesktop) Version() (string, error) { return "", nil }

// MacDesktop finds Orca.app in /Applications, else anywhere Spotlight indexed
// it by bundle identifier, and reads its CFBundleShortVersionString (the
// release version electron-builder stamps; CFBundleVersion may be a CI build
// number).
type MacDesktop struct {
	// Run runs a host command and returns its stdout.
	Run func(name string, args ...string) ([]byte, error)
}

func (d MacDesktop) Version() (string, error) {
	if v, err := d.bundleVersion(defaultApp); err == nil {
		return v, nil
	}
	apps, err := d.spotlightApps()
	if err != nil {
		return "", err
	}
	for _, app := range apps {
		if v, err := d.bundleVersion(app); err == nil {
			return v, nil
		}
	}
	return "", nil
}

// spotlightApps lists the apps Spotlight indexed under BundleID.
func (d MacDesktop) spotlightApps() ([]string, error) {
	out, err := d.Run("mdfind", "kMDItemCFBundleIdentifier == '"+BundleID+"'")
	if err != nil {
		return nil, fmt.Errorf("mdfind %s: %w", BundleID, err)
	}
	var apps []string
	for _, app := range strings.Split(string(out), "\n") {
		// A result becomes an executable path: only an absolute .app counts.
		if filepath.IsAbs(app) && strings.HasSuffix(app, ".app") {
			apps = append(apps, app)
		}
	}
	return apps, nil
}

// checkPairingURL refuses anything but an orca:// link, so it never reaches a
// host command as an option or another scheme's handler. The error does not
// echo it: the link carries the pairing code.
func checkPairingURL(link string) error {
	if !strings.HasPrefix(link, "orca://") {
		return errors.New("orca: the pairing link is not an orca:// URL; refusing to hand it to the Orca desktop app")
	}
	return nil
}

func (d MacDesktop) bundleVersion(app string) (string, error) {
	out, err := d.Run("plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", app+"/Contents/Info.plist")
	return strings.TrimSpace(string(out)), err
}

func (noDesktop) Environments() ([]Environment, error) { return nil, ErrNoCLI }
func (noDesktop) AddEnvironment(string, string) error  { return ErrNoCLI }
func (noDesktop) RemoveEnvironment(string) error       { return ErrNoCLI }
func (noDesktop) OpenPairingLink(string) error         { return errNoDesktop }

var errNoDesktop = errors.New("toolbox looks for the Orca desktop app on macOS only")

// jsonFlag asks the Orca CLI for its JSON envelope instead of prose.
const jsonFlag = "--json"

// bundledCLI is the CLI inside Orca.app: electron-builder's mac
// extraResources put resources/darwin/bin/orca at Contents/Resources/bin/orca.
const bundledCLI = "/Contents/Resources/bin/orca"

// orca runs the Orca CLI with args: the one bundled in each Orca.app found
// (/Applications, then Spotlight), else a user-installed `orca` on PATH.
// ErrNoCLI when none runs. Errors name only the subcommand, never the args:
// a pairing code is one.
func (d MacDesktop) orca(args ...string) ([]byte, error) {
	if out, ok, err := d.runCLI(defaultApp+bundledCLI, args); ok {
		return out, err
	}
	apps, _ := d.spotlightApps() // no Spotlight answer: fall through to PATH
	for _, app := range apps {
		if app == defaultApp {
			continue
		}
		if out, ok, err := d.runCLI(app+bundledCLI, args); ok {
			return out, err
		}
	}
	if out, ok, err := d.runCLI("orca", args); ok {
		return out, err
	}
	return nil, ErrNoCLI
}

// runCLI runs one candidate CLI; ok is false when it is not there.
func (d MacDesktop) runCLI(cli string, args []string) (out []byte, ok bool, err error) {
	out, err = d.Run(cli, args...)
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err == nil {
		return out, true, nil
	}
	sub := strings.Join(args[:2], " ")
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return nil, true, fmt.Errorf("%s %s: %w: %s", cli, sub, err, strings.TrimSpace(string(exit.Stderr)))
	}
	return nil, true, fmt.Errorf("%s %s: %w", cli, sub, err)
}

// Environments reads `orca environment list --json`: the CLI's success
// envelope, {"result":{"environments":[{"name":…,"runtimeId":…,
// "endpoints":[{"endpoint":…},…]},…]}}.
func (d MacDesktop) Environments() ([]Environment, error) {
	out, err := d.orca("environment", "list", jsonFlag)
	if err != nil {
		return nil, err
	}
	var list struct {
		Result struct {
			Environments []struct {
				Name      string `json:"name"`
				RuntimeID string `json:"runtimeId"`
				Endpoints []struct {
					Endpoint string `json:"endpoint"`
				} `json:"endpoints"`
			} `json:"environments"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("orca environment list: unreadable output: %w", err)
	}
	envs := make([]Environment, 0, len(list.Result.Environments))
	for _, e := range list.Result.Environments {
		env := Environment{Name: e.Name, RuntimeID: e.RuntimeID}
		for _, ep := range e.Endpoints {
			env.Endpoints = append(env.Endpoints, ep.Endpoint)
		}
		envs = append(envs, env)
	}
	return envs, nil
}

// AddEnvironment puts the pairing link on the CLI's command line for the
// duration of the call, the way Orca documents `environment add`.
func (d MacDesktop) AddEnvironment(name, pairingURL string) error {
	if err := checkPairingURL(pairingURL); err != nil {
		return err
	}
	_, err := d.orca("environment", "add", "--name", name, "--pairing-code", pairingURL, jsonFlag)
	return err
}

func (d MacDesktop) RemoveEnvironment(name string) error {
	_, err := d.orca("environment", "rm", "--environment", name, jsonFlag)
	return err
}

// OpenPairingLink uses macOS `open`; Orca.app registers the orca:// scheme.
func (d MacDesktop) OpenPairingLink(link string) error {
	if err := checkPairingURL(link); err != nil {
		return err
	}
	_, err := d.Run("open", link)
	return err
}
