package main

import (
	"bytes"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// primaryPool is a pool of default, spare and work with work as the primary, on a clock the test moves.
func primaryPool(t *testing.T) (*pool, *time.Time) {
	t.Helper()
	acc := newClaudeAccounts(makeHome(t, map[string]string{"default": "t-default", "spare": "t-spare", "work": "t-work"}), credentialsFile, "")
	acc.claude = ""
	p := newPool(acc, "http://127.0.0.1:1")
	p.primary = "work"
	now := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return now }
	return p, &now
}

func wantOn(t *testing.T, p *pool, client, session, want string) {
	t.Helper()
	if got := p.current(client, session); got == nil || got.ID != want {
		t.Fatalf("%s/%s is on %v, want %s", client, session, got, want)
	}
}

// wantActive checks the one account status shows the client on.
func wantActive(t *testing.T, p *pool, client, want string) {
	t.Helper()
	var on []string
	for _, row := range p.status() {
		for _, c := range row.ActiveFor {
			if c == client {
				on = append(on, row.ID)
			}
		}
		if row.Primary != (row.ID == p.primary) {
			t.Fatalf("%s primary = %v", row.ID, row.Primary)
		}
	}
	if strings.Join(on, ",") != want {
		t.Fatalf("status shows %s on %v, want %s", client, on, want)
	}
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func TestStatusShowsThePrimaryWheneverRequestsGoOnIt(t *testing.T) {
	logged := captureLog(t)
	p, now := primaryPool(t)
	wantOn(t, p, "shared", "s", "work")
	wantActive(t, p, "shared", "work")
	reset := now.Add(time.Hour)
	p.spend("shared", "work", reset)
	wantOn(t, p, "shared", "s", defaultID)
	wantActive(t, p, "shared", defaultID)
	*now = reset.Add(time.Second)
	wantActive(t, p, "shared", "work") // before any request
	logged.Reset()
	wantOn(t, p, "shared", "s", "work")
	wantOn(t, p, "shared", "s", "work")
	wantActive(t, p, "shared", "work")
	// The move back is in the switch log once, in the form backfill reads.
	if got := strings.Count(logged.String(), "client shared set to claude account work"); got != 1 {
		t.Fatalf("logged %d times: %s", got, logged)
	}
	if _, ok := parseSwitchLine(strings.TrimSpace(logged.String()), time.Local); !ok {
		t.Fatalf("backfill cannot read %q", logged)
	}
}

func TestAPickedAccountWinsOverThePrimaryUntilItIsSpent(t *testing.T) {
	p, now := primaryPool(t)
	wantOn(t, p, "a", "old", "work")
	if !p.setActive("a", "spare") {
		t.Fatal("setActive")
	}
	wantOn(t, p, "a", "new", "spare")
	wantOn(t, p, "a", "", "spare")
	wantOn(t, p, "a", "old", "work") // a running session stays where it is
	wantActive(t, p, "a", "spare")
	wantOn(t, p, "b", "other", "work") // another client is not affected

	// The primary running out does not end the pick; the picked account running out does.
	if next := p.spend("a", "work", now.Add(time.Hour)); next == nil || next.ID != "spare" {
		t.Fatalf("next = %v, want the picked spare", next)
	}
	if next := p.spend("a", "spare", now.Add(2*time.Hour)); next == nil || next.ID != defaultID {
		t.Fatalf("next = %v, want default", next)
	}
	wantOn(t, p, "a", "new", defaultID)
	*now = now.Add(3 * time.Hour)
	wantOn(t, p, "a", "new", "work")
	wantActive(t, p, "a", "work")

	// Picking the primary ends an earlier pick.
	p.setActive("a", "spare")
	p.setActive("a", "work")
	wantOn(t, p, "a", "newer", "work")

	// A picked account another client spent is over too.
	p.setActive("a", "spare")
	p.spend("b", "spare", now.Add(time.Hour))
	wantOn(t, p, "a", "newest", "work")
	*now = now.Add(2 * time.Hour)
	wantOn(t, p, "a", "newest", "work")
}

func TestPickingAnAccountOverTheAPIWorksWithAPrimary(t *testing.T) {
	up := newUpstream(t)
	server, claude := start(t, makeHome(t, map[string]string{"default": "t-default", "work": "t-work"}), up)
	claude.primary = "work"
	if status, body := put(t, server.URL+"/_c/agent_a/_active", `{"id":"default"}`); status != 200 || !strings.Contains(body, `"activeFor":["agent_a"]`) {
		t.Fatal(status, body)
	}
	if status, _ := post(t, server.URL, "/_c/agent_a/v1/messages"); status != http.StatusOK {
		t.Fatal(status)
	}
	if got := strings.Join(up.seen, ","); got != "Bearer t-default" {
		t.Fatalf("sent on %s, want the picked default", got)
	}
}

func TestPrimaryCommandSavesTheNameTheServiceReads(t *testing.T) {
	t.Setenv(cofferAddrEnv, "")
	home := makeHome(t, map[string]string{"work": "t-work"})
	var out bytes.Buffer
	if err := primaryCommand(home, []string{"wrok"}, &out); err == nil || !strings.Contains(err.Error(), `no account named "wrok"`) {
		t.Fatalf("err = %v", err)
	}
	if got := primaryAccount(home, ""); got != "" {
		t.Fatalf("a refused name was saved: %q", got)
	}
	if err := primaryCommand(home, []string{"work"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := primaryAccount(home, ""); got != "work" {
		t.Fatalf("saved %q", got)
	}
	if got := primaryAccount(home, "other"); got != "other" {
		t.Fatalf("the flag does not win: %q", got)
	}
	out.Reset()
	showPrimary(home, &out)
	if out.String() != "Main account: work\n" {
		t.Fatal(out.String())
	}
	if err := os.WriteFile(primaryFile(home), []byte("gone\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	showPrimary(home, &out)
	if !strings.Contains(out.String(), `Warning: the main account is ignored, accounts take turns: no account named "gone"`) {
		t.Fatal(out.String())
	}
	for range 2 { // clearing twice is fine
		if err := primaryCommand(home, []string{"--clear"}, &out); err != nil {
			t.Fatal(err)
		}
	}
	if got := primaryAccount(home, ""); got != "" {
		t.Fatalf("not cleared: %q", got)
	}
}

func TestASecondSignInCannotBeThePrimary(t *testing.T) {
	t.Setenv(cofferAddrEnv, "")
	home := makeHome(t, map[string]string{"again": "t-again", "work": "t-work"})
	writeJSON(t, filepath.Join(home, ".claude-work", ".claude.json"), map[string]any{"oauthAccount": map[string]any{"emailAddress": "again@example.com"}})
	err := primaryCommand(home, []string{"work"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), `second sign-in to the same subscription as "again"`) {
		t.Fatalf("err = %v", err)
	}
}

// The running service follows the file at each discovery and says once what is wrong with the name.
func TestTheServiceFollowsThePrimaryFileAndReportsABadName(t *testing.T) {
	logged := captureLog(t)
	p, now := primaryPool(t)
	name := "wrok"
	p.primary, p.primarySource = "", func() string { return name }
	step := func() string {
		logged.Reset()
		*now = now.Add(discoveryInterval)
		p.list()
		return logged.String()
	}
	if got := step(); !strings.Contains(got, `primary account ignored, accounts take turns: no account named "wrok"`) {
		t.Fatalf("log = %q", got)
	}
	if got := step(); got != "" {
		t.Fatalf("logged again: %q", got)
	}
	wantOn(t, p, "shared", "s", defaultID)
	name = "work"
	if got := step(); !strings.Contains(got, "claude primary account: work") {
		t.Fatalf("log = %q", got)
	}
	wantOn(t, p, "shared", "s", "work")
	name = ""
	if got := step(); !strings.Contains(got, "primary account cleared") {
		t.Fatalf("log = %q", got)
	}
	if got := step(); got != "" {
		t.Fatalf("logged again: %q", got)
	}
	if p.primary != "" {
		t.Fatal(p.primary)
	}
}
