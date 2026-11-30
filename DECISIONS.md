# asm decisions

Agreed 26 November 2026. Go 1.26.0; Cobra commands and pflag flags; pinned
AWS SDK for Go v2; Charm huh for the searchable single-role selector; YAML
identity preferences. Reuse sm authentication code, leaving sm unchanged.

## Configure UX

- Identity selection, agreed 27 November 2026: when identities are saved, show
  the same searchable single-selection UI, with an Add a new identity… entry.
  A known identity proceeds directly to portal settings; Add prompts for a new
  value. With none saved, prompt for text directly. --expected-identity validates
  and uses its supplied value without a selector or identity text prompt.
  Keep case-insensitive deduplication and existing session reuse. Esc/Ctrl+C
  cancels before authentication or configuration writes. Save new identities
  only with the wizard's existing final save confirmation; add no new state.
- Choose an identity, then a known portal (start URL plus SSO region) or Add a
  new portal. List normalised unique pairs from AWS sessions and asm metadata;
  show all portals, including those used by another identity. New values start
  empty. A selected pair supplies both values, preventing cross-portal defaults.
  Explicit identity/start-URL/SSO-region/profile-region flags validate immediately
  and skip their fields; partial portal flags constrain the remaining choices.
  Derive session names from the lowercase username, suffix on portal collisions,
  and reuse existing names across username capitalization changes.
- Reuse a usable SSO token and freshly verify the caller; launch the shared
  isolated CLI/browser login only when required, or when --force-login is supplied.
  Authentication failures get at most one login attempt; other errors stop.
- Discover all accounts/roles, verify identity through a discovered role,
  then show a searchable list with account name/ID, role and existing profile
  names. Highlighting is navigation only; Enter explicitly selects one role.
  Arrows navigate, / filters, Esc or Ctrl+C cancels.
- After account/role selection, edit the account's workload-region set using a
  searchable multi-select with saved selections. Ctrl+A selects/deselects only
  region values; Ctrl+R is the separate Add regions action and preserves the
  current selections when returning to the editor. With no known workload
  regions, enter a list directly. Include known workload regions
  from configuration, never infer them from an SSO region or a built-in list.
  Then choose the profile's default AWS region from that account's set or enter
  another profile-only region. Make default explicit in the selector and input
  titles. --region skips this last question.
- Choose an existing named profile (show safe binding metadata, prioritise a
  matching profile), or Create a new profile and enter a friendly name. Only the
  selected profile is created/replaced. No automatic migration of other profiles.
- Overwrite replaces the COMPLETE profile block with only the generated
  sso_session, sso_account_id, sso_role_name and region. Discard old comments,
  credential providers, region/output choices and every other setting inside
  that block. Preserve all other blocks and session definitions.
- Show old binding metadata and the complete generated replacement block.
  Ask ONE final default-No save confirmation, covering overwrite too. Show
  `y/n` with default `n`; accept single letters or full words, ignoring case.
  Use shared huh controls for selection, text entry and confirmation. Esc/Ctrl+C
  cancels the wizard consistently; display field-specific validation errors.
- Remove Add/Skip prompts, remembered skip behaviour and --include-skipped.
  Reject obsolete skipped-role preferences through strict YAML decoding.
  Unselected roles stay available on every run.
- Cancel leaves AWS configuration and asm preferences unchanged. The standard
  AWS SSO token cache may already have refreshed.

## Authentication and storage

Shared authentication for configure/login and list --check, with offline list
and completion. SDK obtains fresh SSO role credentials and validates account,
permission-set role exactly, and role-session username ignoring case. The role
username is not an immutable Entra object-ID proof. Direct CLI/MCP calls do not
inherit this guard. Incognito worked for the operator on the managed Mac; identity
validation remains required because browser/identity-provider policy can vary.

Replace status with list --check; no status alias. Plain list reads local AWS
configuration and SSO cache metadata only: valid, expired, missing or unknown,
plus time remaining for valid access tokens. Never refresh tokens or contact AWS
in plain list. An unexpired cached token does not prove access or identity, and
expired access tokens may still be refreshable. Read token metadata once per
shared session for consistent rows.

List --check uses the existing no-browser authentication/identity checks for
each named SSO profile. Automatic token refresh is allowed. Check each role
independently, continue after failures, show a result per row and return nonzero
if any check fails. Include detailed failures through the usual error output.
Non-SSO profiles have no SSO token state and are not checked; do not execute
unrelated credential providers. Show cached metadata after checks so refreshed
token expiry is reflected. Never print token values or raw cache errors.

Command failures use an ERROR: prefix on stderr and exit status 1. Use red
only for terminal stderr, respecting NO_COLOR and TERM=dumb.

Agreed disposable-browser flow: every interactive login launches Chrome with
--incognito, --no-first-run and a unique temporary user-data directory. The
independent directory prevents sharing an existing Incognito session. Own the
browser process for that attempt, close it and remove its directory on success,
failure or cancellation. Use bounded graceful shutdown followed by termination
of only that attempt's process group when needed. Report cleanup failures.
Do not reuse or automatically delete legacy persistent browser directories.

Keep per-session locks and reusable AWS token caches. Configure --force-login
forces interactive login even with a usable cached token. Login always
authenticates, with no redundant force or repair flag. Remove --repair, browser
generation and active-directory pointer logic; no compatibility aliases are needed.
Never change organization browser policies, globally log out, or print secrets.

Profiles/sessions live in AWS_CONFIG_FILE or ~/.aws/config. Identity pins and
portal metadata live in ASM_CONFIG_FILE or ~/.asm.yaml on both macOS and Linux.
Keep one owner-only .asm-backup per config file and detect concurrent edits. Replace each file atomically and
attempt AWS rollback if preferences fail; two files cannot form one filesystem
transaction, so backups support interrupted-write recovery. Skip unchanged files and rotate
backups atomically only for changed existing files. After a successful save,
prune recognised numbered regular-file backups, keeping one prior version per
config (keep the newest numbered backup when an unchanged file has no fixed one).
Retain recovery copies on failure and never prune before a successful commit.
Do not touch live configuration/backups during implementation or automated tests. Add missing blank
lines between AWS blocks on save, preserving existing spacing and line endings.
Refuse shared credential-file profile conflicts; never modify ~/.aws/credentials.

Tests use synthetic AWS/token/browser data and mocked SDK transports. Run
unit tests, race checks, vet, build and diff checks. Exercise single selection,
filter/cancel, authentication reuse/failures, whole-block overwrite, preservation
of unselected profiles, cancellation and save rollback. Live login/configuration
writes remain an explicit operator validation step. Commit locally; do not push.

## Microsoft sign-in identity hint

Agreed 27 November 2026: use the expected identity to append Microsoft's
supported login_hint to the initial HTTPS SAML request at
login.microsoftonline.com/<tenant>/saml2. Intercept only document navigation
requests in the login's Incognito tab. The operator's diagnostic run confirmed
that the initial Microsoft navigation uses POST with no SAMLRequest in its query.
Support this POST by appending login_hint to its URL without inspecting or
replacing the body, method or headers. GET still requires a nonempty SAMLRequest
query value, except for a Microsoft sso_reload=true navigation. The operator
confirmed that the page still reloaded after the initial POST hint was accepted
without prefilling. Carry the hint through that reload: attempt it on at most
the first initial SAML document navigation and the first sso_reload=true
navigation per login. On 27 November 2026, the operator confirmed successful
email prefill for the standard-user gitlab-test login with hints accepted on
both the initial POST and the reload POST. Admin identity and other tenant flows
remain unverified. Later submissions in either category remain unchanged.
Preserve all existing URL bytes and SAML parameters, and never override an
existing login_hint query parameter. Do not fill forms, inspect the
DOM, handle passwords/MFA, set cookies, change tenant settings or record
authentication URLs/payloads.

Use chromedp v0.24.0's private pipe transport with the existing browser process
and temporary-directory owner; no debugging TCP listener, Node or driver.
Attach and enable interception before navigating to AWS. Interception is best
effort: setup failures fall back to an ordinary disposable Incognito login;
request failures try to resume the original request and allow manual sign-in.
Normal login output contains only useful progress, a concise verified identity,
and actionable failures. Remove temporary hint diagnostics and their tracking
state, including readiness, request metadata and successful hint/reload messages;
add no debug flag. Do not repeat session/identity details from the configure
prompts or expose the internal bootstrap profile name.
Retain token reuse, identity validation, cancellation and process cleanup.
Validate URL preservation, origin restrictions, pipe exchanges and failure paths
with synthetic browser/AWS responses. A live tenant login remains an operator
validation step; do not capture its SAML request or credentials.

## Build version

Use ggroup's build-version pattern for `asm version`: print
`version: <tag-or-dev> (<short-commit>)`. Embed the exact checked-out Git tag
(or dev) and commit using `make build` / `make install`. Fall back to Go's
embedded module version and VCS metadata for ordinary Go builds. Mark modified
checkouts with -dirty on the commit, including Makefile builds. Builds without
metadata report dev / unknown. Resolve everything from the executable's build
metadata at runtime; never inspect the current working tree or contact AWS.
Do not create release tags as part of adding this command.

## Profile shell startup and EKS

The unified profile-shell workflow below owns region selection, authentication
and the launcher. EKS adds a single-region cluster selector and runs AWS CLI
update-kubeconfig with an explicit profile, region and private temporary path.
Use normal CLI pagination with bounded timeouts. Add no Kubernetes dependencies.
CLI failures expose only known service error codes from bounded stderr; never
emit raw diagnostics, credential-provider messages or kubeconfig contents.

Launch the user's $SHELL (/bin/sh fallback) in the current terminal and working
directory. Bash sources /etc/profile and the first readable normal login profile
(.bash_profile, .bash_login, .profile), falling back to .bashrc. Zsh forwards its
normal startup files through temporary ZDOTDIR proxies and restores ZDOTDIR before
interactive use, including when unsetopt RCS disables later startup files. POSIX
sh uses ENV after its normal login profile. Other shells fail with a clear message.
Use private temporary startup files; never edit dotfiles.

After normal setup, restore the selected AWS profile/region and Kubernetes
context, removing credential overrides from startup files. If readonly variables
prevent restoration, fail rather than open a shell with a misleading prompt.
Keep connection values in the environment separately from startup code, and
neutralize prompt control/expansion syntax in displayed names. Keep aliases and
tools. Install the asm prompt after user prompt hooks; preserving the usual prompt
is unnecessary. Highlight the profile in bold cyan on supported terminals, honoring
NO_COLOR and TERM=dumb. Labels describe the connection selected by asm; commands
and subsequent manual context changes are not intercepted.

Scope changes to the child, preserving the parent environment and kubeconfig.
Use normal AWS profile/token caches for subsequent credentials. Remove temporary
startup files and kubeconfig on exit, startup failure or handled cancellation;
preserve shell exit status when cleanup succeeds. SIGKILL/crashes may leave data.
Tests use synthetic startup files, AWS/browser commands and kubeconfig paths;
live AWS discovery and actual cluster access remain operator validation.

## Internal package boundaries

Agreed 27 November 2026: split the growing main package by responsibility while
preserving command behaviour, configuration formats, authentication and build
version output. Keep the executable entry point and linker-injected version
variables at the Go module root (`src/`).

- src/internal/cli owns Cobra/pflag commands, prompts, searchable selectors and output.
- src/internal/config owns AWS profile metadata/editing, asm preferences (including
  shared region lists and validation), identity/session mappings and transactional
  saves. It does not depend on authentication, EKS workflows or UI libraries.
- src/internal/auth owns the shared authentication service, SSO/STS verification,
  account/role discovery, cached token metadata and AWS CLI login orchestration.
- src/internal/browser owns disposable Chrome lifecycle and Microsoft hint interception.
- src/internal/shell owns AWS/EKS/SSM orchestration and local shell startup/prompts.
- src/internal/eks owns single-region cluster discovery and temporary kubeconfigs;
  selectors are supplied by the CLI without a Cobra/huh dependency.
- src/internal/ssm owns running-instance discovery and interactive Session Manager handoff.
- src/internal/process owns environment isolation, AWS CLI queries and process signalling.

Dependencies flow from CLI workflows to services and configuration/process
helpers. Prefer concrete values and small function injection seams over new
frameworks or generic interfaces. Export only what consumers need; keep parser,
browser protocol and storage internals private. Tests live with the owning
package, with synthetic fixtures shared through src/internal/testutil when useful.

Success means the existing regression coverage and required test/race/vet/build
checks pass after the move, including terminal cancellation/cleanup checks.
No live AWS, browser-policy, token-cache or user-configuration changes are part
of this refactor; there are no new commands, dependencies or config migrations.

## Source directory

Agreed 27 November 2026: keep all Go source, tests, go.mod and go.sum under src/,
separate from repository documentation and example configuration. The module path
and internal package paths stay unchanged. Keep the Makefile at the repository
root: make build still writes ./asm and make install still installs asm into Go's
binary directory. Run direct Go commands from src/ or use go -C src from the root.

## Unified profile shells and shared regions

Agreed 27 November 2026: `asm <profile>` selects one configured region, verifies
AWS authentication through the shared service, and opens a profile shell.
`asm <profile> --eks` uses the same flow and launcher, adding cluster selection
in that region and a private temporary kubeconfig before shell startup. Require
explicit selection even for one region/cluster; Esc/Ctrl+C cancels without a shell.
Region selection is offline and precedes authentication. A single --region value
overrides configured lists and skips the region selector in either mode; validate
it before authentication. Existing management commands keep priority; `asm` without arguments shows help. Complete profile names
at the root as well as for login. Retire `asm eks`, its repeatable/multi-region
--region flag and --all-regions. The root --region flag is a single-region override; configure's existing --region
flag still sets the AWS profile default. There is no cross-region cluster scan
or EC2 region-enumeration call.

Move region lists to top-level regions and accounts.<account-id>.regions in asm
preferences. Do not seed a global region list; configure saves only the account
regions entered by the user and preserves any existing global defaults. One
shared resolver uses account override, global list, then the AWS
profile's workload region; never fall back to the SSO region. `asm list` stays
offline and replaces REGION with REGIONS showing this effective list. Missing
regions display '-' in list and produce an actionable error when opening a shell.
Configure uses generic account-region prompts and previews. Strictly reject the
old eks configuration section: the operator will remove it and configure again.
No compatibility/migration code and no changes to the operator's existing files
are authorized as part of implementation.

Use internal/shell for the shared shell launcher, prompt and orchestration.
Keep selectors and Cobra/pflag in internal/cli, generic preferences/resolution in
internal/config, and EKS-only discovery/kubeconfig work in internal/eks. Both
modes use the same environment isolation, alias/tool setup, terminal handling,
exit status and temporary-file cleanup. Set AWS_PROFILE, AWS_REGION and
AWS_DEFAULT_REGION for the child. General shells preserve the inherited normal
Kubernetes environment; only --eks creates/sets its private kubeconfig. Reset
asm prompt metadata on entry so a nested general shell has no stale cluster label.
Prompts are `profile | region > ` and `profile | region | cluster > `; keep the
profile bold cyan and honor NO_COLOR/TERM=dumb. No new dependencies.

Validate synthetic normal/EKS flows, selector cancellation, authentication
failures, single-region discovery, region precedence and strict schema, offline
list/completion, prompt variants/colors/aliases, child environment isolation,
exit status and cleanup. Run the required test/race/vet/build/diff checks and
synthetic terminal regressions. Commit locally and install; do not push or make
live AWS calls.

## Final review corrections

Agreed 27 November 2026: remove skipped-role YAML compatibility and its migration
logic; this project is unreleased. Preserve current session matching and explicit
profile overwrite behavior, without introducing config migration.

Restore the selected AWS profile, workload region and Kubernetes environment after
normal shell startup files load, and remove credential overrides reintroduced by
those files. Keep aliases/tools and do not edit dotfiles or the parent environment.
Snapshot connection data separately from startup code. The prompt still describes
the selected connection and does not follow later manual changes.

Propagate each command's cancellation context through SDK checks, discovery and
browser login, retaining bounded child timeouts. Never retry or open a browser
after cancellation. Share login-once/retry/identity verification in auth for profile
and configure flows. Configure retains its session lock throughout staged editing;
auth discovery/verification under that lock does not acquire it again.

Bound AWS login stderr and expose only allow-listed AWS service error codes and
exit status. Suppress arbitrary login stdout; print only asm-owned progress text.
Reuse the same safe diagnostic helpers for authentication and EKS. Regression
tests use synthetic startup files, transports and subprocesses; no live AWS or
operator configuration changes. Run required checks, review again and commit
locally without pushing.

## SSM instance sessions

Agreed 27 November 2026: add `asm <profile> --ssm`, mutually exclusive with
--eks. Reuse the region selector (or --region override), environment isolation
and shared identity checks before discovery. Query running EC2 instances only
in the selected region, as explicitly chosen by the operator. Show Name tag,
instance ID and private IP in the existing searchable single-selection UI;
require Enter even for one instance and allow Esc/Ctrl+C without connecting.
Do not require SSM discovery permission or filter by managed-node status.

After selection, run `aws --profile PROFILE --region REGION ssm start-session
--target INSTANCE` in the current terminal. Hand the process directly to the
AWS CLI so it owns its Session Manager plugin and exit status, without a local
wrapper shell or temporary kubeconfig. Do not change the remote prompt or run
remote setup commands. Validate instance IDs and display tag text safely.
Check for aws and session-manager-plugin and report missing prerequisites.
SSM agent readiness, connectivity and access are checked by AWS when connecting.

Keep instance discovery/connection in internal/ssm, UI in internal/cli and
orchestration in internal/shell. Share the existing bounded/sanitised AWS CLI
query runner through internal/process with EKS, without compatibility aliases,
new SDK dependencies or config changes. Tests use synthetic CLI/plugin scripts,
AWS responses and temporary config; do not start live sessions. Verify region/
profile scoping, mutual exclusion before authentication, discovery errors,
selector cancellation, terminal handoff and exit status. Run required checks,
review, commit locally and install; do not push.

AWS references: [Start a session](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-sessions-start.html)
and [EC2 describe-instances](https://docs.aws.amazon.com/cli/latest/reference/ec2/describe-instances.html).

## Consistency review corrections

Agreed 27 November 2026: address the four follow-up review findings. Run existing
Bash/Zsh prompt hooks with function-local copies of AWS/Kubernetes connection
variables, so hook changes cannot escape into the interactive shell. Keep other
hook effects, aliases and tools, command status and subsequent manual connection
changes. Keep the asm prompt after user hooks, including failed hooks.

Pass the selected workload region explicitly into shared authentication for AWS,
EKS and SSM access. Use it for STS verification, keeping the SSO hosting region
separate. Login and list checks retain profile-region behavior when no override
is supplied. Centralize authentication parsing-error redaction in auth so all
commands give the same safe error without exposing cache/response values.

Read shared credentials metadata when resolving AWS source profiles and validating
staged configuration; never retrieve credentials, execute credential providers or
modify the credentials file during these reads. Preserve the existing refusal to
overwrite a profile also present in that file. Add synthetic regressions for all
four findings, run the required checks and terminal flows, review again, commit
locally and install. Do not make live AWS calls or change operator configuration.

## Access shortcuts inside asm shells

Agreed 30 November 2026: install eks, ssm and web shell functions in asm's
private temporary startup files, after normal shell setup. They take precedence
over those names inside asm shells only; do not modify user dotfiles or the parent
shell. Reuse the running asm executable and existing flag-based flows, including
shared authentication, selectors, cancellation and cleanup. Add no dependencies
or alternate command implementations.

Use the shell's current AWS_PROFILE and AWS_REGION without another region prompt.
Forward flags so, for example, eks --region eu-west-1 overrides the current region.
The EKS shortcut switches the current shell as specified below.
SSM disconnect and flow cancellation return to the current asm shell. Web
opens the Console and leaves the shell available. Include shortcuts in ordinary
and EKS shells for all supported shells. Protect the executable path from startup
and prompt-hook overrides, quote argument values and handle reserved profile names
through the existing -- separator. Validate with synthetic shell/CLI flows only.

## EKS switching in the current shell

Agreed 30 November 2026: the eks shortcut must update the current asm shell,
without another shell layer. Keep its working directory, aliases, local settings
and process; one exit returns to the user's original shell. Reuse existing auth,
region overrides, discovery, selection and kubeconfig generation. A cancelled or
failed switch preserves the existing environment, prompt and kubeconfig.

Stage each switch in a private request directory under the shell startup directory.
An internal hidden --shell-update flag writes a small shell update file only after
successful selection and kubeconfig creation. The shortcut sources that file on
success. Keep values shell-quoted, prohibit arbitrary update destinations, and
never put credential values in the update file. The outer asm process owns all
switch directories and cleans them on shell exit or handled interruption. Preserve
ordinary asm <profile> --eks startup and the existing SSM/web shortcut behavior.
Test successful/repeated switches, cancellation, failures, current-shell identity,
prompt/region updates and cleanup using synthetic data only.

## Isolated AWS Console windows

Agreed 30 November 2026: web and --web open a fresh isolated Chrome/Chromium
Incognito instance with a unique temporary user-data directory per invocation.
Reuse the disposable browser launcher and pinned private-pipe transport. Existing
browser sessions and AWS authentication/identity verification remain unchanged.

Return to the shell after local browser startup. A detached asm helper owns each
Console window beyond the calling command or shell lifetime. Pass its sensitive
federation URL through a private stdin pipe, never command arguments or files.
Navigate using the browser's private control pipe, without request interception,
DOM access, passwords, payload logging or a debugging TCP port. Disable browser
protocol logging. Use an explicit startup acknowledgement and bounded cancellation.
Create a private Console context through Target.createBrowserContext; startup
Incognito contexts are outside DevTools' context registry. Monitor that owned
context and close the instance/remove its directory
when its final tab closes, including on macOS where Chrome can otherwise remain
running without windows. Signal only owned processes. Abrupt crashes/SIGKILL can
leave temporary files, as with other disposable browser flows.

Use a hidden internal helper command; do not add user-facing flags or dependencies.
Test independent concurrent windows, launcher exit, early failure/cancellation,
private flags, URL/credential non-disclosure and cleanup with synthetic browsers.
Run the standard checks, commit locally and install without pushing or live login.

## Removing a configured profile

Agreed 30 November 2026: add asm remove [profile]. With no argument, use the
existing searchable single selector for named AWS config profiles; preserve
`default`. Support profile completion and require a default-No y/n confirmation
(single letters/full words, case-insensitive). Preview only safe binding metadata,
never raw profile blocks or credential values.

Remove the selected complete AWS config block, preserving other bytes, shared SSO
sessions, identity/account/global preferences and token caches. Never modify the
shared credentials file, including path aliases. Refuse profiles present in that
file and source_profile
references from other profiles in either file. Removal is offline and does not
terminate running shells or Console windows. A removed profile cannot be used for
future CLI credential lookups until configured again.

Reuse configuration locking, snapshots, atomic replacement and single backups.
Serialize configure/remove with the same lock; recheck shared credential conflicts
and references immediately before save. Preserve absent preferences as absent when
saving their original nil contents. Reuse the shared confirmation control with a
command-specific question. Validate previews, selection/cancellation, references,
concurrent edits, backups, byte preservation and completion with synthetic files.
Commit locally and install; do not remove any operator profiles during testing.
