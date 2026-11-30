# asm — AWS Session Manager

A standalone AWS authentication and profile configuration CLI with profile shells,
optional isolated EKS access and EC2 connections through Session Manager. Cobra provides commands and completion, pflag parses flags, and Charm huh
provides the searchable selectors. Go 1.26.0 and the official AWS SDK for Go v2 are used.

Install from a local checkout with `make install` at the repository root. The
Makefile runs Go inside `src/`. Interactive login requires
AWS CLI v2 with named SSO-session support. Sign-in and Console windows require
Chrome/Chromium. The keyboard
selector requires a terminal.
This version targets macOS and Linux. Authentication was extracted from sm;
Profile shells use your usual shell. EKS setup uses the AWS CLI; install kubectl
to use Kubernetes commands inside an EKS shell.

## Build and version

```sh
make build
make install
asm version
```

`make build` creates `./asm`; `make install` installs into Go's binary directory.
Both embed the exact checked-out Git tag, or `dev` when HEAD is not tagged,
and the commit. The output matches ggroup's format, for example:

```text
version: v1.2.3 (abc1234)
version: dev (abc1234-dirty)
```

The commit is shortened to seven characters; `-dirty` identifies a build from a
modified checkout. `VERSION` and `COMMIT` can be supplied to make by a release
build. Plain `go -C src build .` / `go -C src install .` also work, using Go's
embedded module and VCS metadata, including a Git-derived pseudo-version when
supplied by Go.
Missing metadata falls back to `dev` / `unknown`. The command reads only the
binary's build information, so it works outside the checkout without Git or
AWS access.

## Shell completion

Commands and flags support shell completion. Commands accepting `<profile>`
(`asm <profile>`, `asm login <profile>` and `asm remove [profile]`) dynamically
suggest names from
AWS_CONFIG_FILE or ~/.aws/config,
filtered by the typed prefix. Completion is offline and does not open a browser.

For Bash, load the `bash-completion` package from ~/.bashrc. On Apple Silicon
macOS with Homebrew, its loader is `/opt/homebrew/etc/profile.d/bash_completion.sh`.
Install asm's generated script in the user completion directory:

```sh
mkdir -p "${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions"
asm completion bash > "${XDG_DATA_HOME:-$HOME/.local/share}/bash-completion/completions/asm"
```

Start a new Bash session, or load it immediately after loading bash-completion:

```sh
source <(asm completion bash)
```

Then type `asm login example-` and press Tab to complete a profile name. Profiles added
later are available immediately. `asm completion --help` lists other supported shells.

## Configure one role

```sh
asm configure
asm configure --expected-identity developer-admin@example.com
```

1. Choose a saved identity, or **Add a new identity…**. With none saved, enter
   one directly. Choose a known AWS portal, displayed as `start URL | SSO region`,
   or **Add a new portal…**. New portal fields are empty; no URLs or regions are
   built in. Known portals include AWS sessions and saved asm portal metadata.
   The same URL in different SSO regions appears as separate choices.
2. asm reuses a usable SSO token and verifies fresh role credentials. When login
   is required, it opens a disposable Incognito browser and validates the user.
3. Choose ONE account/role. Rows show account name/ID, role and existing profiles.
4. Edit the account's workload regions using Space to toggle selections and Enter
   to confirm. Existing account regions are selected, or saved global regions for
   a new account. Ctrl+A selects/deselects region values. Ctrl+R adds more regions
   and returns to the editor with the selections preserved. With no known workload
   regions, enter a comma-separated list.
   Identity Center regions are never used as workload-region defaults.
5. Choose this profile's default AWS region from the account list, or explicitly
   enter another region for this profile only. This does not alter the account's
   shared region list.
6. Choose an existing profile to overwrite, with its current binding shown, or
   **Create a new profile…** and enter a friendly name. A matching existing profile
   appears first. Only this profile's complete block is replaced.
7. Review the complete new block and settings. Confirm using `y/n` (default `n`);
   single letters and full words are accepted, ignoring case. Run configure again
   to choose another role; a usable login avoids another browser round trip.

All selections require Enter, including a one-item list. Use arrows to navigate,
`/` to filter and Space to toggle multiple regions. Esc/Ctrl+C cancels from text
fields and selectors without saving. Validation explains what needs correcting.
`--expected-identity`, `--start-url`, `--sso-region` and `--region` validate and skip
those fields. A partial portal override offers only choices matching its supplied
URL or SSO region; it never borrows a region from another portal.

New session names are derived from the lowercase username, for example
`developer-admin@example.com`; there is no --session flag. A username used with another
portal/SSO region gets a stable suffix so an existing session is not repointed.
Existing identity-derived session names are reused across username capitalization
changes, preserving their AWS token cache. The SSO region and default AWS
workload region are separate settings.

Only the selected profile, its required session/identity preferences and the
account's region preferences change; existing global defaults are preserved.
Existing friendly names can be reused.
No other profiles are migrated, updated or deleted. Unselected roles remain
available on the next run. Obsolete skipped-role preferences are rejected;
there is no compatibility or migration path.

An existing name replaces the ENTIRE profile block. All old settings, comments,
credential providers, output format and region choices within it are discarded.
The replacement contains only sso_session, sso_account_id, sso_role_name and the
chosen region. The preview identifies the overwrite and shows the complete new
block. There is one final save confirmation, with no separate overwrite prompt.
The default profile is preserved; configure uses distinct named profiles.

Cancellation leaves AWS configuration and asm preferences unchanged. The normal
SSO token cache may already have refreshed.

## Remove a profile

```sh
asm remove                 # choose a profile from the searchable selector
asm remove example-test    # select it by name (supports Tab completion)
```

Review its account, role and session, then confirm with `y/n` (default `n`).
Esc/Ctrl+C cancels without saving. Removal deletes that profile's complete block
from the AWS config and keeps one backup using the normal save mechanism.
Other profiles, SSO sessions, asm preferences and cached tokens are preserved;
`default` is excluded. Profiles referenced by another profile's `source_profile`,
or also present in the shared credentials file, must be resolved first.
This operation is offline. Existing shells and Console windows remain open;
future commands needing the removed profile require it to be configured again.

## Open a profile shell or the AWS Console

```sh
asm example-dev
asm example-dev --region eu-west-1
asm example-dev --eks
asm example-dev --eks --region eu-west-1
asm example-dev --ssm
asm example-dev --ssm --region eu-west-1
asm example-dev --web
asm example-dev --web --region eu-west-1
```

Without `--region`, choose one region from the searchable selector. Use arrows,
`/` to filter, Enter to select, or Esc/Ctrl+C to cancel. One region still requires
explicit selection. A single `--region` value skips the region selector and
replaces the configured list for this invocation; comma-separated/multiple-region
values are not supported. Region selection is offline and precedes authentication.
STS verification uses the selected workload region; Identity Center requests use
the session's SSO region.

asm then verifies the profile's identity through its shared authentication flow,
reuses usable SSO tokens, and signs in only when needed. It sets `AWS_PROFILE`,
`AWS_REGION` and `AWS_DEFAULT_REGION` for the child shell, leaving the parent
shell and configuration files unchanged. Ordinary profile shells preserve the
inherited Kubernetes environment and create no kubeconfig.

With `--eks`, asm lists clusters only in the chosen region, then shows a second
searchable single-selection list. It runs `aws eks update-kubeconfig` with explicit
profile/region and a fresh kubeconfig path in a private temporary directory.
The child receives `KUBECONFIG` pointing only to that file. Local AWS and EKS
shells share authentication, environment setup, the launcher, prompt and cleanup.

With `--ssm`, asm follows the same region selection and identity checks, lists
running EC2 instances in that region, then opens the same searchable selector.
Rows show Name tag (or unnamed), instance ID and private IP. Enter explicitly
selects an instance, including a one-item list; Esc/Ctrl+C cancels. asm starts
`aws --profile PROFILE --region REGION ssm start-session --target INSTANCE` in
the current terminal. The AWS CLI owns the Session Manager plugin and exit
status; exiting returns directly to your original shell. The remote instance
supplies its shell and prompt. This mode creates no local shell or kubeconfig.
`--eks`, `--ssm`, and `--web` are mutually exclusive.

With `--web`, asm uses the selected region and the same verified IAM Identity
Center role credentials to open the AWS Console in a fresh isolated Chrome or
Chromium Incognito window. Each invocation has its own temporary browser data,
so different accounts can stay open independently. The command returns after
browser startup; the Console stays open even if you leave the asm shell. Closing
its last tab closes that browser instance and cleans up its temporary data.
Crashes or SIGKILL can leave temporary files. This mode requires a named SSO
session in the standard AWS partition and creates no local shell. If the cached
SSO session needs renewal, asm runs its normal sign-in flow first.

SSM connections require the AWS CLI and the local
[Session Manager plugin](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-sessions-start.html).
The profile needs `ec2:DescribeInstances` for discovery and its usual Session
Manager permissions for the selected instance. The list is running EC2 instances;
AWS checks SSM readiness, connectivity and session access when connecting. asm
uses no SSM inventory API or additional managed-node discovery permission.

`asm` without a profile displays help. Existing commands such as `list` and
`configure` retain priority over profile names; use `asm -- list` for a profile
literally named `list`. The old `asm eks` subcommand and `--all-regions` scan have
been removed.

## Shortcuts inside an asm shell

After starting an ordinary or EKS shell, use `eks`, `ssm` or `web` to start
that access flow with the current `AWS_PROFILE` and `AWS_REGION`. The region
selector is skipped. Flags still work, for example:

```sh
eks                       # choose a cluster and switch this shell to it
ssm                       # choose an instance and connect
web                       # open the AWS Console
eks --region eu-west-1     # use another region for this flow
```

`eks` updates the current shell's kubeconfig, region and prompt after successful
selection. It preserves your working directory, aliases and shell settings; one
`exit` returns to your normal shell. Cancelling or failing the switch leaves the
current context untouched. Temporary kubeconfigs are removed when the asm shell
ends. Disconnecting SSM returns to the current asm shell; `web` leaves it open.
These functions reuse the existing asm flows and take precedence over commands
or aliases with the same names only inside asm shells. No dotfiles are changed.

## Shared regions

Global regions and optional account-ID overrides live in `~/.asm.yaml`
(or ASM_CONFIG_FILE), alongside identity/session preferences:

```yaml
regions: [ap-southeast-1, eu-west-1]
accounts:
  "123456789012":
    regions: [eu-west-1]
```

Resolution is account override, global list, then the AWS profile's configured
workload region. Identity Center's region is not a workload-region default.
Lists must be nonempty; whitespace and duplicate entries are normalized. Account
settings apply across friendly profile names, roles and sign-in identities.
`--region` overrides that resolution in both shell modes. Configure offers
an account-region editor, retaining saved selections when revisited. There are
no built-in region defaults, and configure does not create a global region list
automatically.

The previous `eks:` configuration section is no longer accepted. There is no
migration or implicit rewrite; start again with `asm configure` after removing
old preferences. Removing asm preferences leaves existing AWS profiles in place.

## Shells and prompts

Bash, Zsh and POSIX `sh` are supported through `$SHELL` (`/bin/sh` fallback).
Private temporary startup files load your usual setup, including aliases/tools,
then restore the selected AWS/Kubernetes environment and install the prompt
automatically. Terminal sessions show an ASM banner once at startup.
Startup-file credential overrides are removed. Bash/Zsh prompt
hooks keep working, with AWS/Kubernetes connection variables local to the hooks;
their exports and unsets cannot change the interactive connection. Other hook
effects, aliases and tools remain available. Manual changes between prompts are
preserved; no shell configuration changes are needed.
Bash loads `/etc/profile` and the first readable `.bash_profile`, `.bash_login` or
`.profile`, falling back to `.bashrc` when none exists. Zsh forwards its normal
startup files and restores `ZDOTDIR`. For `sh`, asm loads `/etc/profile`,
`~/.profile`, and the startup file selected by the resulting `ENV` value.

```text
example-dev | eu-west-1 >
example-dev | eu-west-1 | cluster-name >
```

For Bash and Zsh, the profile is bold cyan on supported terminals. `NO_COLOR`
and `TERM=dumb` disable color. The prompt labels the connection selected by asm;
manual changes to AWS variables or Kubernetes contexts do not update it. Exiting
returns to your original prompt. Display names are sanitized for shell/terminal
safety; the actual AWS profile/cluster bindings are unchanged.

For EKS, the context name is `profile/region/cluster`. Normal profile/token caches
remain in use, including kubectl's `aws eks get-token` calls. Cluster discovery
uses normal CLI pagination and bounded timeouts, without EC2 region enumeration.
Permissions require `eks:ListClusters` and `eks:DescribeCluster`. Known AWS service
error codes may be shown; raw CLI stderr and kubeconfig contents are never printed.
Kubernetes permissions and endpoint network access are still required.

Exit the shell to return. Temporary startup files and, with `--eks`, kubeconfig
files are removed on shell exit, startup failure or handled cancellation. The
shell's exit status is preserved when cleanup succeeds. SIGKILL/crashes can leave
temporary data behind. Commands within the shell are not intercepted by asm.

## Authentication

```sh
asm list
asm login example-prod
asm configure --force-login
asm list --check
asm completion bash
```

`list` displays profiles with effective `REGIONS` (account/global/profile fallback),
cached SSO access-token state (`valid`, `expired`,
`missing` or `unknown`) and time remaining for valid tokens. It is offline and
never refreshes tokens. Profiles sharing a session share the same token expiry.
Malformed or unreadable cache data is `unknown`; profiles without a named SSO
session show `-`. Token values are never displayed.

`list --check` additionally checks each named SSO profile's AWS access and expected
identity without opening a browser. It may refresh tokens. The CHECK column shows
`verified`, `login required`, `wrong identity` or `failed`; other profile types
show `not checked`. All rows are shown even if a check fails, with detailed errors
and a nonzero exit status. Expiry reflects any refresh during the checks.
An unexpired cached token does not prove current access or identity, and expired
access tokens may still refresh successfully. There is no separate status command.

Completion stays offline. `login` always performs browser authorization through
the shared login service. Configure opens a browser only when authentication is
missing/invalid, or when --force-login is provided. Network, permission and
wrong-user failures stop; authentication errors permit at most one interactive
login attempt. Cancellation interrupts SDK requests and browser login and never
starts another login attempt. CLI diagnostics expose only known AWS error codes
and exit status, never raw authentication output. All authentication flows redact
SDK parsing errors that could quote values from cached authentication data or
responses.

A cached token for the wrong user fails identity validation without another browser
attempt. During configure, retry with
`asm configure --force-login --expected-identity USER`; this works before a profile
exists. Force-login authenticates again before checking the resulting session.

SDK checks use the current SSO token, bypassing the CLI's on-disk role-credential
cache. They verify account and configured permission-set role exactly, and compare
the role-session username ignoring case. Missing identity pins fail closed for
`login` and `list --check`. The wizard establishes the expected identity before
authenticating.

Command failures print `ERROR:` to stderr and exit with status 1. Errors appear in
red when stderr is a terminal; redirected output stays plain. Set `NO_COLOR=1`
to disable colour.

Every interactive login starts Chrome with `--incognito`, `--no-first-run` and a
unique temporary data directory. This prevents sharing cookies with personal
browsing or an earlier login window. asm closes only that login's browser and
removes its directory when login succeeds, fails or is cancelled. Shutdown is
bounded; unresponsive browser processes are terminated and cleanup failures are
reported. An abrupt crash or SIGKILL can leave temporary data behind.

asm attempts to supply the expected identity to Microsoft's initial SAML sign-in
request using the documented `login_hint` parameter. It controls only this
Incognito tab over a private DevTools pipe and attempts the hint on its first
HTTPS SAML document navigation to `login.microsoftonline.com`. GET requires a
nonempty SAMLRequest query value; the first `sso_reload=true` navigation may
also receive the hint without that query value. POST adds the hint to the URL
while leaving the method, headers and body untouched. Existing query bytes,
SAML parameters and login_hint query parameters are preserved. At most one
initial request and one reload are amended per login; later submissions in
either category remain unchanged. The operator verified email prefill for the
standard-user login with hints on both the initial POST and its reload POST;
other identities and tenant flows may behave differently. Password and MFA
entry remain manual; asm does not inspect forms, set cookies or log browser
traffic.

If request interception cannot start, asm opens an ordinary disposable Incognito
window and asks you to enter the identity manually. Rejected hint changes resume
the original request where possible. Other identity providers and sign-in flows
continue normally without a hint. Successful hint interception is silent; actual
prefill behaviour depends on Microsoft's sign-in flow.
GET requests without SAMLRequest or sso_reload=true remain unmodified.
This integration uses the pinned chromedp Go library; no browser driver, Node
runtime or debugging TCP port is used.

AWS tokens remain in the normal session cache for reuse and refresh. There are
no persistent asm browser profiles or repair generations. Old browser directories
are unused and left untouched. `login` always authenticates;
`configure --force-login` forces authentication instead of reusing cached tokens.
There is no `--repair` flag. Organization policies are unchanged; identity
verification still rejects an unexpected user if device-level SSO selects one.
The username check is not an immutable Entra object-ID proof.

## Configuration and saving

Profiles/sessions live in AWS_CONFIG_FILE or ~/.aws/config. Identity pins and
portal metadata live in ~/.asm.yaml on macOS and Linux. ASM_CONFIG_FILE overrides
this path.

The wizard creates its preferences. For existing profiles,
[config.example.yaml](config.example.yaml) can also seed identity pins. There
is no implicit migration from sm configuration or browser storage.

Other AWS blocks, their comments and settings are preserved. Saving adds missing
blank lines between blocks, retaining existing blank lines and line endings.
Existing session registration scopes are retained and account-access scope is
added if needed. The staged configuration is parsed with the SDK before save.
Source profiles in the shared credentials file are included in metadata validation, without fetching
credentials or executing credential providers.
Files must be regular files; symlinks are refused. Profiles also present in the shared
credentials file require separate resolution; asm never modifies that file.

Only changed files are rewritten or backed up. Each existing file gets one
owner-only backup beside it, with the fixed suffix `.asm-backup`, containing its
previous contents. Rotation is atomic; unchanged files keep their existing backup.
After a successful save, recognised numbered regular-file backups are pruned to
one retained version per config. An unchanged file without a fixed backup keeps
its newest numbered backup. Unrelated files and symlinks are never pruned. Existing
live backups are not touched until a successful configuration update.

Backup paths are reported; copies may contain sensitive AWS settings. Detected
concurrent edits abort saving. Each file is replaced atomically, and asm attempts
AWS rollback if preferences fail to save. Two files cannot form one filesystem
transaction. Failure preserves recovery copies and skips pruning; a crash between
writes may require recovery from those backups.

Locks serialize asm operations per SSO session and configure operations. Other
tools do not participate. Direct CLI/SDK/MCP calls do not inherit asm's identity
guard and can replace shared token caches. Use this login path consistently and
run `asm list --check` before those tools. Credentials/raw AWS config contents
are never printed. Credential-process integration is outside this version.
See [DECISIONS.md](DECISIONS.md).

## Verification

From the repository root, run `go -C src test ./...`,
`go -C src test -race ./...`, `go -C src vet ./...` and `git diff --check`.
Tests use temporary configs/token caches, fake browser commands and SDK
transports. Keyboard-model tests exercise navigation, filtering and cancellation.
Live SSO authentication and actual AWS configuration writes require operator
validation and are not part of automated tests.

## Code layout

All Go source, tests and module files live in `src/`. `src/main.go` holds the
executable entry point and build-version variables. Commands, prompts and selectors
live in `src/internal/cli`. Internal packages separate
configuration and transactional saves (config), shared SSO authentication (auth),
disposable browser ownership (browser), shared profile-shell workflows/startup
(shell), EKS cluster/kubeconfig operations (eks), EC2 discovery and Session Manager
connections (ssm), and shared AWS CLI query/process/environment helpers (process). Tests live beside their owning code;
`src/internal/testutil` shares synthetic fixtures only. See the package boundaries in
[DECISIONS.md](DECISIONS.md) before changing dependencies.
