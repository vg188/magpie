# Fork releases and updates

The `vg188/magpie` fork keeps application source here and publishes builds
in `vg188/magpie-releases`. The release repository owns its workflow,
independent Ed25519 signing secret, attestations and the `updates` branch.
It does not use official feeds, signing keys or channel picks.

## Runtime and configuration

The publisher stamps `ForkRepository`, `ForkReleaseRepository`,
`ForkSigningKey` and `ForkUpdateBranch` in
[`fork.go`](../../internal/update/fork.go). The checked-in public key,
[`update-key.pub`](../../build/fork/update-key.pub), must equal the release
configuration's public key before a build is made. Private signing
material is never in source or in the application.

[`latestInBuild`](../../internal/update/update.go) routes marked builds
to `latest.json`, `stable.json` or `daily.json` on the independent branch.
[`NotesFeed` and `askNotes`](../../internal/update/notes.go) read its
`notes.json`; [`ReleasePage`](../../internal/update/notes.go) names the
independent release. A read failure remains an update error. Existing
site-only preferences cannot direct the fork to the official channel:
[`Source`](../../internal/update/source.go) uses GitHub for its own
assets and attestations.

Every fork update requires a signature, including a lower numeric
version or an explicit test feed. [`Release.verify`](../../internal/update/signed.go)
uses the fork's public key and binds the version and hashes to the
checksum list. [`attestationIdentity` and `fetchAttestations`](../../internal/update/attest.go)
use the independent repository's `release.yml` identity. Unmarked
official builds retain their existing signing and update behavior.

[`settingsState`](../../internal/gui/api.go) exposes immutable `updateFork`
build metadata. [`updatesource.js`](../../internal/gui/assets/updatesource.js)
shows the repository and branch in Settings and keeps mirror advice on
the fork's GitHub source. CLI advice uses
[`DownloadSite`](../../internal/update/fork.go).

## Publication and state transitions

[`Fork Release`](../../.github/workflows/fork-release.yml) dispatches an
exact SHA to the independent publisher. Its
[`release.yml`](https://github.com/vg188/magpie-releases/blob/main/.github/workflows/release.yml)
runs [`Fork CI`](../../.github/workflows/fork-ci.yml) against that SHA,
including the full Linux suite, Windows updater suite, race checks and
both browser engines. All compilation runs in GitHub Actions. Only
passing builds whose source SHA is contained in source `main` publish.

The publisher builds both desktop architectures and seven CLI targets,
checks the Windows desktop, signs checksums and adds GitHub provenance.
A complete release has 18 files, including `BUILD-INFO.txt`, checksums
and signature. macOS packages have an intact ad-hoc signature and no
Apple notarization; Windows has no Authenticode certificate.

Release tags belong to the independent publisher's `main`. Signed build
information records the exact application source, while provenance and
release notes identify the workflow commit that actually ran. The publisher
targets `main` when creating a new release, so a branch advancing during
the build does not require extra workflow-write privileges for an old target.

Publication recovery can reuse an earlier signed bundle only after all
backend, browser, platform and Windows smoke jobs in its completed run
passed. It verifies every file against the original signature and binds
the signed build information to the requested source, version and run.
Verification failures, missing jobs, later failed attempts and altered
payloads are refused; a new build remains the default.

Only after every file is public does the publisher update its `updates`
branch. Failed builds or signatures leave its previous state. Versions
use semver ordering, so a late older release cannot replace the newest
feed. Stable uses Monday's UTC cutoff minus three days, Daily the latest
20:00 UTC cutoff. The first release initializes all picks; urgent
releases advance them. Hourly refresh uses verified manifests only.

Upgrading the previous manually updated fork requires one desktop
installation. Windows [`settle`](../../internal/update/install.go) installs
the selected fork even with a higher official resource version, retaining
the install directory and provider data. A running predecessor follows
the existing idle restart path.

## Verification

Source Actions remain disabled; the publisher's [Verify application source](https://github.com/vg188/magpie-releases/blob/main/.github/workflows/verify-source.yml) calls `Fork CI` for an exact source SHA without signing, publishing or updating feeds. `format_only` returns a cloud gofmt patch and static guards without compiling. The manual `ui_only` input runs static checks and the provider-policy, routing, update and Library browser suites without compiling backend tests. Publication leaves both false and requires every backend and browser check, including configurable routing and retry regressions.
Page suites run on separate Ubuntu 24.04 workers and install only their
matrix browser, using the pinned Playwright dependency table rather than a
moving Ubuntu image. Routing semantics and routing layout run as separate
suites, preserving every test without putting a slow WebKit suite over one
step's time budget. All matrix jobs remain required. The synchronized official browser regressions
also cover sidebar group folds, provider grouping/drag and removal, linked Claude
connection, saved-proxy failover, sign-in notices, gallery sorting, bulk Library
sharing and the short allowance window. Both last-member first-token outcomes
(eligible brief handover and no-eligible-alternative reconnect) run in the early
backend and race checks. Each runs one browser test file at a time; the source
commit is still the publisher's exact `source_ref`.
Rule-mode verification connects mock vendors to actual HTTP gateway listeners,
covering selected/default destinations, rejection, JSON and SSE, explicit unary
compaction, severed 200 replies and cancellation. First-token stalls at the last
selected member follow the custom provider policy without an implicit reconnect
or another member; pass, exhausted fallback, bounded retries and continuous
recovery are covered. Imported lone-candidate first-token retries and the brief
rest handover run early on Linux and Windows, before expensive fault injections;
the handover also joins race checks. A negative guard removes its priority and
must fail the original one-ask-per-member assertion. Its negative guards remove each
selection/default/key/budget/compaction protection and require the matching
behavioral failure. The routing page suite includes Smart create/edit, shared-group mappings,
shared savings-card folds, hide/restore controls and pictures, gallery/group
widths, General settings, plan-bar alignment, savings proof, group history and
recent-request replay. Rule-mode history records unmatched-only edits and
restores the version's destination; replay tests preserve rematching, explicit
alternatives and rejection instead of implicit fallback. Negative guards remove
those protections individually and require the corresponding behavior to fail. The touch-only savings-card
check uses the matrix engine too, so neither browser job launches an uninstalled
second browser.
Upstream page regressions cover model/key names and picks, remote local models,
sidebars and panels, Sessions and Usage scopes, forwarded artifacts, privacy,
shared instructions and Library plugin updates. The synchronized speech-model
picks, release-note switch, whole-folder skill updates, first-token labels and
routing trace repaint tests run in both browser engines as well. The token row's
credit estimates and exclusions, and the monthly-refill day input, keep their
synchronized regressions in those page lists. Imported regressions also cover
provider budgets, account controls, decision-classifier drafts, empty-list
history, routing savings in the chosen currency, group token trends,
in-flight-number repainting, sixty-request retention, panel balance and
wallpaper grounds, and touch-card controls. The
shared navigation-error helper has no-browser regressions in the static job. The sidebar edge test runs
first, in a five-minute upstream-job step, followed by the panel's font-width
check. Both paths are checked before long suites, so input stalls and clipped
provider identities fail early. It captures
the viewport and samples the same bottom-edge pixels in a canvas. After the
snapshot, keyboard activation closes Settings without sending pointer input
through the masked scroller; mask, ink and fit assertions remain unchanged.
Name-suffix round trips and transient provider Budget menu choices use native
keyboard activation instead of waiting for pointer-stable frames while the
sidebar or menu redraws. Saved-name choices, exact budget POSTs, no unexpected
writes and page-error assertions remain unchanged.
The provider page suite checks account switching, risk-confirmation interactions
and group-page screenshots first, in a six-minute step. Account screenshots wait
for the returned selection to redraw; risk tests activate the tile label apart
from its interactive badge. Group-page comparisons settle matching redraws after
forcing a full repaint and sample the pane from viewport snapshots. This exact
comparison uses Chromium's software paint path; the other suites keep its
default acceleration. Equality remains exact; both images and their DOM geometry
and computed paint styles are kept on a mismatch. The suite also checks name masking, account-risk
marks and proxy selection at first sign-in. Token figures are checked with
an enlarged German font as well, so the no-clipping check does not depend on
Windows and Linux sharing font metrics. The panel's balanced-wire check also
uses an enlarged provider name. Both wire gaps are derived from the actual
font's natural name widths, keeping the computer whole before the account. The strict menu-scroll fixture supplies
the imported token-statistics read without allowing unknown API calls. Static
model-picker guards distinguish model selection from catalog-price and media-kind
metadata menus; an unregistered model picker still fails the guard.
Rule-mode JSON/SSE destination
checks also exercise the imported Interactions API through the same gateway
selection path. These are verification
jobs only: they never publish, install or rewrite a live provider configuration.

Config-shaped model-hook checks explicitly ask the fake provider when it acts
only when asked, so their gateway-list assertions do not depend on a sign-in's
background listing. The backend repeats this check across ten fresh starts.

Listener startup and same-port rebind regressions run with 20 race
repetitions. Their [negative guards](../../.github/scripts/check-listener-guards.py)
remove each imported fix, require its behavioral failure, and restore the
source byte-for-byte before the full Linux suite. The same-port rollback
anchor names the retry call, not its indentation. Sharing-off privacy and
recovery checks join the race run; a negative guard removes the no-wider
rollback decision and requires the sharing-off regression to fail.
The read-only [mutation preflight](../../.github/scripts/check-mutation-anchors.py)
checks routing and listener anchors in the static job before compilation.
It never imports the scripts' Go-running module loops, invokes their main
functions or writes source; its no-backend tests check those boundaries and
both old/new indentation. A stale anchor fails this early check, not only
an expensive backend run. Behavioral negatives remain mandatory afterwards.

`TestForkBuild*` in
[`fork_channel_test.go`](../../internal/update/fork_channel_test.go) checks
branch ownership, channels, notes, mandatory signatures, version replay
and provenance with fake servers. Installer regressions are in
[`fork_test.go`](../../internal/update/fork_test.go).
[`settings-update-source.test.cjs`](../../internal/gui/tests/settings-update-source.test.cjs)
checks the fork branch in five languages and both engines. Release Python
regressions cover late publication, cutoffs, initialization, urgent picks,
missing builds, signature tampering and version replay. The built CLI
checks the published default feed before the release
workflow completes.
