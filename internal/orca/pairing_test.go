package orca

import (
	"bytes"
	"errors"
	"io/fs"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// fakeApp is an Orca desktop app whose pairing store is envs. noCLI makes the
// environment calls fail as with no Orca CLI; openErr fails OpenPairingLink.
type fakeApp struct {
	envs    []Environment
	noCLI   bool
	openErr error
	rmErr   error
	addErr  error
	calls   []string
}

func (a *fakeApp) Version() (string, error) { return "", nil }

func (a *fakeApp) Environments() ([]Environment, error) {
	a.calls = append(a.calls, "list")
	if a.noCLI {
		return nil, ErrNoCLI
	}
	return a.envs, nil
}

func (a *fakeApp) AddEnvironment(name, url string) error {
	a.calls = append(a.calls, "add "+name+" "+url)
	if a.addErr != nil {
		return a.addErr
	}
	a.envs = append(a.envs, Environment{Name: name})
	return nil
}

func (a *fakeApp) RemoveEnvironment(name string) error {
	a.calls = append(a.calls, "rm "+name)
	if a.rmErr != nil {
		return a.rmErr
	}
	a.envs = slices.DeleteFunc(a.envs, func(e Environment) bool { return e.Name == name })
	return nil
}

func (a *fakeApp) OpenPairingLink(url string) error {
	a.calls = append(a.calls, "open "+url)
	return a.openErr
}

// shellEndpoint is the address an Orca Shell's server offers pairings for.
const shellEndpoint = "ws://127.0.0.1:6768"

// Two servers of one Orca Shell: the one an environment was paired with
// before its data volume was recreated, and the one serving now.
var (
	oldShellEnv  = Environment{Name: "toolbox", RuntimeID: "old-runtime", Endpoints: []string{shellEndpoint}}
	newShellServ = Server{RuntimeID: "new-runtime", Endpoint: shellEndpoint}
)

// offerOf counts the times the Orca Shell is asked for an offer.
func offerOf(url string, asked *int) func() (string, error) {
	return func() (string, error) { *asked++; return url, nil }
}

func TestPairAddsTheEnvironmentFromTheOrcaShellsOffer(t *testing.T) {
	app := &fakeApp{envs: []Environment{{Name: "laptop"}}}
	asked := 0
	if err := Pair(app, "toolbox", Server{}, false, offerOf("orca://pair?code=a", &asked), &bytes.Buffer{}); err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if !slices.Equal(app.calls, []string{"list", "add toolbox orca://pair?code=a"}) {
		t.Errorf("desktop calls = %q, want a list then an add from the offer", app.calls)
	}
}

func TestPairSkipsAnEnvironmentTheAppAlreadyHas(t *testing.T) {
	app := &fakeApp{envs: []Environment{{Name: "toolbox"}}}
	asked := 0
	if err := Pair(app, "toolbox", Server{}, false, offerOf("orca://pair?code=a", &asked), &bytes.Buffer{}); err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if asked != 0 || !slices.Equal(app.calls, []string{"list"}) {
		t.Errorf("offers = %d, desktop calls = %q; want no pairing call", asked, app.calls)
	}
}

// TestPairReplacesAnEnvironmentOfAnotherServer: a recreated data volume
// gives the Orca Shell's server a new identity, and the environment the app
// kept under the same name can no longer connect to it.
func TestPairReplacesAnEnvironmentOfAnotherServer(t *testing.T) {
	app := &fakeApp{envs: []Environment{oldShellEnv}}
	asked := 0
	var out bytes.Buffer
	if err := Pair(app, "toolbox", newShellServ, false, offerOf("orca://pair?code=e", &asked), &out); err != nil {
		t.Fatalf("Pair: %v", err)
	}
	want := []string{"list", "rm toolbox", "add toolbox orca://pair?code=e"}
	if !slices.Equal(app.calls, want) {
		t.Errorf("desktop calls = %q, want %q", app.calls, want)
	}
	if !strings.Contains(out.String(), "another server") {
		t.Errorf("output %q does not say the environment belonged to another server", out.String())
	}
}

// TestPairKeepsAnEnvironmentUnlessItIsKnownToBeAnotherServers: only two
// known, different identities replace an environment; a missing one (an
// older Orca CLI, a record without it) keeps the environment.
func TestPairKeepsAnEnvironmentUnlessItIsKnownToBeAnotherServers(t *testing.T) {
	for _, tc := range []struct{ name, saved, serving string }{
		{"same server", "runtime-a", "runtime-a"},
		{"saved identity unknown", "", "runtime-a"},
		{"serving identity unknown", "runtime-a", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &fakeApp{envs: []Environment{{Name: "toolbox", RuntimeID: tc.saved, Endpoints: []string{shellEndpoint}}}}
			asked := 0
			if err := Pair(app, "toolbox", Server{RuntimeID: tc.serving, Endpoint: shellEndpoint}, false, offerOf("orca://pair?code=f", &asked), &bytes.Buffer{}); err != nil {
				t.Fatalf("Pair: %v", err)
			}
			if asked != 0 || !slices.Equal(app.calls, []string{"list"}) {
				t.Errorf("offers = %d, desktop calls = %q; want the environment kept", asked, app.calls)
			}
		})
	}
}

// TestPairKeepsAnEnvironmentThatPointsElsewhere: an environment the user
// saved as toolbox for a server of their own is not the Orca Shell's to
// replace (CODING_STANDARDS: removing host state the command did not create
// is opt-in); only one at the Orca Shell's endpoint is.
func TestPairKeepsAnEnvironmentThatPointsElsewhere(t *testing.T) {
	for _, tc := range []struct {
		name      string
		endpoints []string
	}{
		{"another address", []string{"ws://192.168.1.20:6768"}},
		{"no endpoint reported", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &fakeApp{envs: []Environment{{Name: "toolbox", RuntimeID: "old-runtime", Endpoints: tc.endpoints}}}
			asked := 0
			serving := newShellServ
			if err := Pair(app, "toolbox", serving, false, offerOf("orca://pair?code=g", &asked), &bytes.Buffer{}); err != nil {
				t.Fatalf("Pair: %v", err)
			}
			if asked != 0 || !slices.Equal(app.calls, []string{"list"}) {
				t.Errorf("offers = %d, desktop calls = %q; want the environment kept", asked, app.calls)
			}
		})
	}
}

func TestPairKeepsAnotherServersEnvironmentWhenNoOfferComes(t *testing.T) {
	app := &fakeApp{envs: []Environment{oldShellEnv}}
	offer := func() (string, error) { return "", errors.New("server gone") }
	if err := Pair(app, "toolbox", newShellServ, false, offer, &bytes.Buffer{}); err == nil {
		t.Fatal("Pair succeeded without an offer")
	}
	if !slices.Equal(app.calls, []string{"list"}) {
		t.Errorf("desktop calls = %q, want no removal before an offer", app.calls)
	}
}

func TestPairDoesNotAnnounceARePairingThatFailedToRemove(t *testing.T) {
	app := &fakeApp{envs: []Environment{oldShellEnv}, rmErr: errors.New("store locked")}
	asked := 0
	var out bytes.Buffer
	serving := newShellServ
	if err := Pair(app, "toolbox", serving, false, offerOf("orca://pair?code=h", &asked), &out); err == nil {
		t.Fatal("Pair succeeded although the removal failed")
	}
	if out.Len() != 0 {
		t.Errorf("output %q announces a re-pairing that did not happen", out.String())
	}
}

// TestPairNamesTheWayBackWhenTheReAddFails: the old environment is gone by
// then and cannot be restored (its pairing code was single-use), so the
// output does not claim a re-pairing and the error says how to add it again.
func TestPairNamesTheWayBackWhenTheReAddFails(t *testing.T) {
	app := &fakeApp{envs: []Environment{oldShellEnv}, addErr: errors.New("store locked")}
	asked := 0
	var out bytes.Buffer
	err := Pair(app, "toolbox", newShellServ, false, offerOf("orca://pair?code=i", &asked), &out)
	if err == nil || !strings.Contains(err.Error(), "toolbox orca pair") {
		t.Fatalf("Pair = %v, want an error naming toolbox orca pair", err)
	}
	if out.Len() != 0 {
		t.Errorf("output %q announces a re-pairing that did not happen", out.String())
	}
}

func TestPairForcedRemovesAndReAddsTheEnvironment(t *testing.T) {
	app := &fakeApp{envs: []Environment{{Name: "toolbox-work"}}}
	asked := 0
	if err := Pair(app, "toolbox-work", Server{}, true, offerOf("orca://pair?code=b", &asked), &bytes.Buffer{}); err != nil {
		t.Fatalf("Pair: %v", err)
	}
	want := []string{"list", "rm toolbox-work", "add toolbox-work orca://pair?code=b"}
	if !slices.Equal(app.calls, want) {
		t.Errorf("desktop calls = %q, want %q", app.calls, want)
	}
}

func TestPairWithoutTheCLIOpensTheLink(t *testing.T) {
	app := &fakeApp{noCLI: true}
	asked := 0
	var out bytes.Buffer
	if err := Pair(app, "toolbox", Server{}, false, offerOf("orca://pair?code=c", &asked), &out); err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if !slices.Equal(app.calls, []string{"list", "open orca://pair?code=c"}) {
		t.Errorf("desktop calls = %q, want the link opened", app.calls)
	}
}

func TestPairPrintsTheLinkWhenOpeningItFails(t *testing.T) {
	app := &fakeApp{noCLI: true, openErr: errors.New("no open command")}
	asked := 0
	var out bytes.Buffer
	if err := Pair(app, "toolbox", Server{}, false, offerOf("orca://pair?code=d", &asked), &out); err != nil {
		t.Fatalf("Pair: %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("orca://pair?code=d")) {
		t.Errorf("output %q lacks the link", out.String())
	}
}

// fakeCLI is a Mac whose Orca CLI sits at cli ("" for none) and prints out;
// every command it runs lands in ran.
func fakeCLI(cli, out string, ran *[]string) MacDesktop {
	return MacDesktop{Run: func(name string, args ...string) ([]byte, error) {
		*ran = append(*ran, name+" "+strings.Join(args, " "))
		if name == cli {
			return []byte(out), nil
		}
		switch name {
		case "mdfind":
			return nil, nil
		case "orca":
			return nil, &exec.Error{Name: name, Err: exec.ErrNotFound}
		}
		return nil, &fs.PathError{Op: "fork/exec", Path: name, Err: fs.ErrNotExist}
	}}
}

const listJSON = `{
  "id": "local",
  "ok": true,
  "result": {"environments": [
    {"id": "e1", "name": "laptop"},
    {"id": "e2", "name": "toolbox", "runtimeId": "9c9234a2", "pairedDeviceId": "d1", "endpoints": [{"id": "ws-e2", "kind": "websocket", "endpoint": "ws://127.0.0.1:6768"}]}
  ]},
  "_meta": {"runtimeId": "local"}
}`

func TestMacDesktopListsWithTheCLIInsideTheApp(t *testing.T) {
	var ran []string
	got, err := fakeCLI("/Applications/Orca.app/Contents/Resources/bin/orca", listJSON, &ran).Environments()
	want := []Environment{{Name: "laptop"}, {Name: "toolbox", RuntimeID: "9c9234a2", Endpoints: []string{"ws://127.0.0.1:6768"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Environments = %+v, %v; want laptop, and toolbox with its runtime ID and endpoint", got, err)
	}
	if ran[0] != "/Applications/Orca.app/Contents/Resources/bin/orca environment list --json" {
		t.Errorf("first command = %q, want the bundled CLI", ran[0])
	}
}

func TestMacDesktopFallsBackToTheCLIOnPath(t *testing.T) {
	var ran []string
	d := fakeCLI("orca", "{}", &ran)
	if err := d.AddEnvironment("toolbox", "orca://pair?code=x"); err != nil {
		t.Fatalf("AddEnvironment: %v", err)
	}
	if last := ran[len(ran)-1]; last != "orca environment add --name toolbox --pairing-code orca://pair?code=x --json" {
		t.Errorf("last command = %q, want the add through orca on PATH", last)
	}
	if err := d.RemoveEnvironment("toolbox"); err != nil {
		t.Fatalf("RemoveEnvironment: %v", err)
	}
	if last := ran[len(ran)-1]; last != "orca environment rm --environment toolbox --json" {
		t.Errorf("last command = %q, want the rm through orca on PATH", last)
	}
}

func TestMacDesktopWithoutAnyCLIReportsErrNoCLI(t *testing.T) {
	var ran []string
	if _, err := fakeCLI("", "", &ran).Environments(); !errors.Is(err, ErrNoCLI) {
		t.Errorf("Environments = %v, want ErrNoCLI", err)
	}
}

func TestMacDesktopKeepsThePairingCodeOutOfItsErrors(t *testing.T) {
	d := MacDesktop{Run: func(string, ...string) ([]byte, error) { return nil, errors.New("exit status 1") }}
	err := d.AddEnvironment("toolbox", "orca://pair?code=secret")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("AddEnvironment = %v, want an error without the code", err)
	}
}

func TestMacDesktopOpensTheLinkWithOpen(t *testing.T) {
	var ran []string
	if err := fakeCLI("open", "", &ran).OpenPairingLink("orca://pair?code=y"); err != nil || ran[0] != "open orca://pair?code=y" {
		t.Errorf("OpenPairingLink ran %q, %v; want open with the link", ran, err)
	}
}

// TestMacDesktopRefusesALinkThatIsNotOrcas: the link reaches a host command's
// argv, so anything but an orca:// link — an option, another scheme —
// is refused before any command runs, without echoing it (it may carry a code).
func TestMacDesktopRefusesALinkThatIsNotOrcas(t *testing.T) {
	for _, link := range []string{"", "-secret", "--pairing-code=secret", "https://secret.example", "orca:secret", "ORCA://secret", " orca://secret"} {
		var ran []string
		d := fakeCLI("orca", "{}", &ran)
		for op, call := range map[string]func() error{
			"AddEnvironment":  func() error { return d.AddEnvironment("toolbox", link) },
			"OpenPairingLink": func() error { return d.OpenPairingLink(link) },
		} {
			err := call()
			if err == nil || (link != "" && strings.Contains(err.Error(), "secret")) {
				t.Errorf("%s(%q) = %v, want a refusal that does not echo the link", op, link, err)
			}
		}
		if len(ran) != 0 {
			t.Errorf("link %q ran %q, want nothing run", link, ran)
		}
	}
}

// TestMacDesktopTakesOnlyAbsoluteAppPathsFromSpotlight: a Spotlight result
// becomes an executable path, so only absolute paths ending in .app count.
func TestMacDesktopTakesOnlyAbsoluteAppPathsFromSpotlight(t *testing.T) {
	var ran []string
	d := MacDesktop{Run: func(name string, args ...string) ([]byte, error) {
		ran = append(ran, name)
		if name == "mdfind" {
			return []byte("Orca.app\n-rf.app\n/Users/me/Orca\n/Users/me/Apps/Orca.app\n"), nil
		}
		return nil, &fs.PathError{Op: "fork/exec", Path: name, Err: fs.ErrNotExist}
	}}
	_, _ = d.Environments()
	want := []string{"/Applications/Orca.app/Contents/Resources/bin/orca", "mdfind", "/Users/me/Apps/Orca.app/Contents/Resources/bin/orca", "orca"}
	if !slices.Equal(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}
}
