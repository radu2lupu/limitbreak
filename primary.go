package main

// The primary ("main") account: the Claude account every request goes on whenever it is not spent,
// the others being a fallback. Its name is in a config file, so the installed service has it without
// flags and a reinstall keeps it; `serve --primary` or $LIMITBREAK_PRIMARY wins over the file.

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// primaryFile is where `limitbreak primary` keeps the name.
func primaryFile(home string) string {
	return filepath.Join(home, ".config", "limitbreak", "primary")
}

// primaryAccount is the primary account's name: override when not empty, else the file's; empty
// when neither names one.
func primaryAccount(home, override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	raw, _ := os.ReadFile(primaryFile(home))
	return strings.TrimSpace(string(raw))
}

// primaryProblem is why name cannot be the primary among these accounts; empty when it can.
func primaryProblem(list []account, name string) string {
	if !isAccount(list, name) {
		return fmt.Sprintf("no account named %q", name)
	}
	if first := sameAs(list)[name]; first != "" {
		return fmt.Sprintf("%q is a second sign-in to the same subscription as %q; use %q", name, first, first)
	}
	return ""
}

// setPrimary takes the primary's name as read with the accounts found, and logs it, or what is
// wrong with it, when that changed. Called with p.mu held.
func (p *pool) setPrimary(name string, found []account) {
	if name != p.primary {
		p.primary = name
		clear(p.chosen)
	}
	note := ""
	if name != "" {
		note = fmt.Sprintf("%s primary account: %s", p.provider.name(), name)
		if problem := primaryProblem(found, name); problem != "" {
			note = fmt.Sprintf("%s primary account ignored, accounts take turns: %s", p.provider.name(), problem)
		}
	} else if p.primaryNote != "" {
		note = fmt.Sprintf("%s primary account cleared", p.provider.name())
	}
	if note != p.primaryNote && note != "" {
		log.Print(note)
	}
	p.primaryNote = note
}

// preferred is the account the client goes on before any rotation: the one picked for it by hand,
// else the primary; nil when there is none or it is spent. Called with p.mu held.
func (p *pool) preferred(client string, list []account, now time.Time) *account {
	find := func(id string) *account {
		for i := range list {
			if list[i].ID == id && !p.spentUntil[id].After(now) {
				return &list[i]
			}
		}
		return nil
	}
	if p.primary == "" {
		return nil
	}
	if p.chosen[client] {
		if acc := find(p.active[client]); acc != nil {
			return acc
		}
	}
	return find(p.primary)
}

// primaryFor is the primary when the client's requests go on it now, else nil. Called with p.mu held.
func (p *pool) primaryFor(client string, list []account, now time.Time) *account {
	if acc := p.preferred(client, list, now); acc != nil && acc.ID == p.primary {
		return acc
	}
	return nil
}

// servedAccounts is the Claude accounts the service on this machine rotates (with Coffer set up, only
// the synced ones; see serve).
func servedAccounts(home string) []account {
	a := newClaudeAccounts(home, "auto", "")
	if cofferAddress(home) != "" {
		a.managedOnly = true
		a.credentials = credentialsFile
	}
	return a.list()
}

// primaryCommand is `limitbreak primary [name|--clear]`.
func primaryCommand(home string, args []string, out io.Writer) error {
	path := primaryFile(home)
	switch {
	case len(args) > 1:
		return fmt.Errorf("usage: limitbreak primary [name|--clear]")
	case len(args) == 0:
		if primaryAccount(home, "") == "" {
			fmt.Fprintln(out, "No main account; accounts take turns. Set one with `limitbreak primary <name>`.")
			return nil
		}
		showPrimary(home, out)
		return nil
	case args[0] == "--clear":
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		fmt.Fprintln(out, "No main account now; accounts take turns. The running proxy follows within 30 seconds.")
		return nil
	}
	name := args[0]
	if problem := primaryProblem(servedAccounts(home), name); problem != "" {
		return fmt.Errorf("%s (`limitbreak list` shows the accounts)", problem)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(name+"\n"), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(out, "Main account: %s. The running proxy uses it within 30 seconds.\n", name)
	return nil
}

// showPrimary prints the saved primary account, or why it is ignored; nothing when none is saved.
func showPrimary(home string, out io.Writer) {
	name := primaryAccount(home, "")
	if name == "" {
		return
	}
	if problem := primaryProblem(servedAccounts(home), name); problem != "" {
		fmt.Fprintf(out, "Warning: the main account is ignored, accounts take turns: %s. Fix it with `limitbreak primary <name>`.\n", problem)
		return
	}
	fmt.Fprintf(out, "Main account: %s\n", name)
}
