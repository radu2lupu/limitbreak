# Logins from Coffer

Status: implemented and tested on branch `logins-from-coffer` (Limit Break and Coffer). Coffer with the conditional put is deployed; identities and rules exist; the Claude logins are published and synced. The default Grok and Codex logins are published by the main session with `share default --as` (rollout order below).
Decided by the owner, 2026-11-21: "each device should have its own limitbreak running. And they should access the
creds from coffer or somethng."

## Problem

Every Mac runs its own Limit Break and signs in on its own. To use one login on a second Mac the first Mac
pushed a copy over SSH (`share`, and a serve-time loop for Grok). That has three faults:

- Macs push logins to each other, so each needs SSH access to the others and the other must be awake.
- The copy is token-only (Grok) or a 1-year token (Claude); a Mac that holds the real login is a special owner.
- Rotating logins (Grok's refresh token, Codex's) cannot simply be copied: two Macs that each spend the same
  refresh token sign each other out.

## Design

Coffer is the one shared store of provider logins. Each Mac keeps a local copy in the login dir the provider
already uses and keeps working when Coffer is unreachable.

**Paths.** `limitbreak/<provider>/<account>` holds the login (provider `claude`, `codex` or `grok`; account is
a named account; a Mac's default login is published under a name, see "A default login"). `limitbreak/lease/<provider>/<account>` holds the refresh lease.

**Value.** Grok and Codex: the provider's own `auth.json`, whole, refresh token included (Coffer is the place a
refresh token may live). Claude: the 1-year token record (`{token, expiresAt, createdAt}`); a Claude sign-in's
refresh token has a hard end and is never shared. OpenCode keys are static API keys that Limit Break only reads
for usage; they are not synced.

**Local copy and state.** `~/.grok-<name>`, `~/.codex-<name>`, `~/.claude-<name>` as before. The file
`~/.local/state/limitbreak/coffer-sync.json` records, per path, the Coffer version last synced and a
fingerprint of the login synced then (a hash, no secret). A path in that file is a *synced account*; that is
what `GET /_status` reports as `"shared": true` (Grok), so the app keeps reading what it reads now.

**Sync loop** (every 5 minutes in `limitbreak serve`, and `limitbreak sync` once):

1. List `limitbreak/<provider>/*`. Every path is a candidate; the Mac installs one it has no local dir for.
   What a Mac may read is decided by its Coffer rules, not by Limit Break. A dir that is a login of its own
   (not tracked) is never overwritten.
2. For each synced account compare three things: Coffer's version, the version last synced, and the local
   fingerprint.
   - Coffer moved, local did not: install Coffer's login (written to a temp file and renamed).
   - Local moved (grok refreshed it, or `limitbreak renew`), Coffer did not: write it back with
     `PUT ?if-version=<last synced>`.
   - Both moved: the login whose access token ends later wins; a tie goes to Coffer. A winning local login is
     written back with the version just read.
   - Coffer unreachable: nothing changes; the next tick retries. A local change stays pending.
3. A write that loses the compare-and-swap (409) writes nothing; the next tick reads again.

**Refresh ownership (Grok, Codex).** A refresh token is spent by exactly one Mac at a time:

1. Take the lease: read `limitbreak/lease/...` (version `v`, `{holder, expires}`), and if it is free or
   expired write `{me, now+3min}` with `if-version=v`. Losing the race means someone else holds it; do nothing.
2. Sync the account (so a refresh another Mac already did is picked up). If the login is no longer due, stop.
3. Run the provider's own refresh on the local copy (`grok models`, `codex app-server`), then write the result
   back with `if-version`. Release the lease.

The proxy's request-time refresh and the loop's proactive refresh (Grok under 3 h left, Codex under 24 h) both
go through the same guarded function, so there is one path. No lease, no refresh: with Coffer unreachable a
rotating login is not refreshed (its token is good for hours; the cost is that an account whose token ends
during a long Coffer outage stops until Coffer is back). The lease is a client-clock expiry with a TTL much
larger than clock skew and a refresh (1 min timeout); it is a courtesy that keeps two Macs from trying at once,
the compare-and-swap on the login itself is what stops two Macs from both writing back.

**Coffer change.** A conditional write: `PUT /v1/secrets/<path>?if-version=N`, 409 when the latest version
(a tombstone counts) is not N, `coffer put --if-version`. Coffer branch `logins-from-coffer`, CH-0004.

**Replaced.** `share <host>` / `unshare <host>` over SSH, the serve-time Grok push, `import-grok` and
`import-token`, `grok-shares.json`. `limitbreak share [name...] [--provider P]` now publishes a named local
login to Coffer; `unshare` stops tracking it (the Coffer copy stays; delete it with the admin command below).
`grok-placeholder` stays, and so do `shared` and `tokenEnds` in `/_status`.

**Client.** Limit Break keeps a ~150-line Coffer HTTP client of its own (`coffer.go`) instead of importing the
Coffer module: Limit Break is `go 1.22` with no dependencies and is built with `CGO_ENABLED=0` inside the app's
build script, while Coffer is `go 1.25` with SQLite and its own `internal/` packages. The wire contract is three
requests (get, put with `if-version`, list) and is checked by tests against a fake Coffer that speaks it, and by
one run against a real Coffer built from the branch in a temp dir.

**Configuration (per Mac).** Address: `LIMITBREAK_COFFER_ADDR` or the file `~/.config/limitbreak/coffer`
(e.g. `http://192.0.2.10:8795`). Token: `LIMITBREAK_COFFER_TOKEN_FILE`, else `~/.config/limitbreak/coffer-token` (0600). Managed Claude accounts use a mode-0600 cache in their account directory. The first sync after upgrade populates missing caches from Coffer. No address or no token: sync is off and Limit Break behaves as a
Mac with no Coffer.

## A default login

The owner signs a provider in on the laptop as the default account (`~/.grok`, `~/.codex`) and must not have to sign in again under a name. `limitbreak share default --as <name> --provider grok|codex` publishes that dir under `limitbreak/<provider>/<name>`:

- The state entry for that path gets `default: true`: on **this** Mac the local copy is the default dir, so install, write-back, the lease-guarded refresh (`guard` finds the account by dir) and the sync loop's proactive refresh all use `~/.grok`/`~/.codex`. Every other Mac has no such flag and installs `~/.<provider>-<name>`. No Mac installs a Coffer login into its own default dir unless its own state says `default`.
- `/_status` and `syncedAccounts` count only non-default entries as `shared`, so the owner's default stays the default account and the other Macs show `shared: true` as before.
- Refused: no login in the default dir; `~/.<provider>-<name>` already holds a login (two copies would spend one refresh token); the default is already published under another name; Claude (its default login is in the Keychain, not a dir); and `--as` anywhere but `share default`.
- `unshare <name>` on the owner stops tracking and leaves `~/.grok` as it is; `share default --as <name>` again re-tracks it when Coffer holds the same login.

## Failure modes

| What breaks | Result |
| --- | --- |
| Coffer unreachable | Local logins keep working; no rotating refresh; local changes stay pending and are written back later. |
| A Mac crashes after refreshing, before write-back | Its local file holds the new login; the first tick back sees a local change and writes it back (CAS). Others cannot refresh meanwhile only while the lease lasts (3 min); after that a second Mac may spend the old, already-rotated token and fail. Recovery: sign in again on one Mac and `limitbreak share`. |
| Two Macs both write back | One wins the CAS; the other reads again and installs the winner's login. |
| Clock skew above the lease TTL | Two Macs may refresh at once; the second write-back conflicts and the first login wins. |
| Coffer rule missing | 403: that Mac installs and publishes nothing; `limitbreak sync` prints the reason. |
| A CLI refreshes the default dir outside the lease | grok/codex may refresh `~/.grok`/`~/.codex` on their own. The next pass sees a local change and writes it back with the compare-and-swap; if another Mac also moved the login the later token end wins. Limit Break's proactive refresh (Grok under 3 h, Codex under 24 h) comes before the CLIs' own threshold and holds the lease, so this is rare. The residual risk is a Mac spending an old refresh token in the minutes before the next pass; recovery is the same sign-in as for a crash. |
| Account removed in Coffer | The local copy stays and keeps being tracked; nothing is pushed back. |

## Verification

- `go vet ./... && go test ./...` in `limitbreak` and `coffer`.
- Tests with a fake Coffer and two Macs (separate home dirs): publish and install, one refresh across two Macs,
  lease held and expired, Coffer down then back, write-back of a local change, both-changed conflict, crash
  between install and state write, refusal to touch a foreign dir, Claude token install with a rejecting
  validator, and 16 concurrent lease takers with one winner.
- One run of two Limit Break processes against a real Coffer built from the branch, in a temp dir with its own
  identities and a temp port (not the server's Coffer, not any Mac's live Limit Break).

## Admin steps (the owner's session; nothing here has been run)

Values go in on stdin from a file or the Keychain, never on a command line. `SERVER` runs the commands on the
server as `_coffer`; `IP_<mac>` is that Mac's tailnet IP.

1. **Deploy Coffer with the conditional put** (the branch `logins-from-coffer` of `~/Code/coffer`), the way the
   README's "Deploy" section describes, and restart the daemon. Without it every write-back is a 404/405 and
   Limit Break stays read-only.
2. **One identity per Mac** (prints the token once; store it in that Mac's restricted token file):

   ```sh
   ssh server
   sudo -n -u _coffer /usr/local/bin/coffer identity add --dir /var/db/coffer limitbreak@laptop
   sudo -n -u _coffer /usr/local/bin/coffer identity add --dir /var/db/coffer limitbreak@server
   sudo -n -u _coffer /usr/local/bin/coffer identity add --dir /var/db/coffer limitbreak@desktop
   ```

   Store each token on its own Mac, from stdin:
   `(umask 077; mkdir -p ~/.config/limitbreak && cat > ~/.config/limitbreak/coffer-token)` (paste, Ctrl-D), then
   `printf 'http://192.0.2.10:8795' > ~/.config/limitbreak/coffer`.
3. **Rules** (read, write and list on `limitbreak/*`, pinned to the Mac's tailnet IP; a Mac that should not get
   a login gets a narrower pattern, e.g. `limitbreak/grok/*` only):

   ```sh
   for m in laptop server desktop; do
     sudo -n -u _coffer /usr/local/bin/coffer rule add --dir /var/db/coffer \
       --subject "limitbreak@$m" --pattern 'limitbreak/*' --ops read,write,list --ip "$(eval echo \$IP_$m)"
   done
   ```
4. **First import of each existing login**, published from the Mac that holds it with that Mac's own
   identity (no admin write needed). The laptop's default Grok and Codex (new CLI binary):

   ```sh
   limitbreak share --provider grok default --as personal
   limitbreak share --provider codex default --as personal   # a different name if the Codex email differs
   ```

   A named dir (`~/.grok-<name>`, `~/.codex-<name>`, `~/.claude-<name>`) is published without `default`:

   ```sh
   limitbreak share --provider grok <name>     # likewise --provider codex, and claude after `limitbreak renew <name>`
   limitbreak sync                             # on each other Mac: installs it as ~/.grok-<name>
   ```

   If the owner prefers an admin write for a login already in a file:
   `ssh server 'sudo -n -u _coffer /usr/local/bin/coffer put --dir /var/db/coffer limitbreak/grok/<name>' < ~/.grok-<name>/auth.json`
   (the file goes in on stdin; the admin put needs no `--if-version`. `limitbreak share` on a Mac that holds the
   identical login then only tracks it, and `limitbreak sync` on any other Mac installs it).
5. **Delete a login** that should leave Coffer: `rule rm --dir /var/db/coffer <id>` removes a Mac's access to it; the
   secret itself is removed with `DELETE /v1/secrets/limitbreak/<provider>/<account>` through an identity with write
   (there is no `coffer delete` command). A delete is a tombstone version, so a later conditional publish of the same
   path conflicts for ever: put it again with the unconditional admin `coffer put` (step 4's second form), after
   which the Macs track it as any other version.
6. **The server's Grok** (`~/.grok-shared`, an SSH-pushed token-only copy that the app reads through `/_status`).
   Chosen: the owner publishes its default Grok as `personal`, and the server installs it as `~/.grok-personal`
   (a real name, not `shared`). `shared` would collide with the server's untracked `~/.grok-shared`, which the sync
   refuses to overwrite ("holds a login of its own that differs"), and the app reads `shared: true` and
   `tokenEnds` from whichever account is synced, so `/_status` keeps its shape. Rollout order, so the server's Grok
   never has no valid login:
   1. Laptop, new CLI binary: `limitbreak share --provider grok default --as personal`. The laptop and the server
      now hold the same rotating refresh token, so do step 2 at once.
   2. Replace the laptop's serving binary (its loop then writes back every refresh). The SSH push to
      `~/.grok-shared` stops here; its token ends 2026-11-21 23:37 CET and is still valid meanwhile.
   3. Replace the server's serving binary, or run `limitbreak sync` there first: it installs `~/.grok-personal`
      with a fresh login. Check `/_status` shows it with `shared: true` and a `tokenEnds` in the future. The
      server does not refresh for hours on a fresh token.
   4. Only then remove the server's `~/.grok-shared` and `~/.local/state/limitbreak/grok-shares.json`; any client
      the app pointed at `shared` follows the new account by `/_status`.
   Residual risk: until step 2 the laptop's CLI may refresh outside Coffer's view; the next pass writes it back
   (later token end wins).
7. Remove the SSH pushes' leftovers on each other Mac when convenient (`grok-shares.json`, a `~/.grok-shared`
   that was only a pushed copy).
