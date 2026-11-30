# asm — AWS Session Manager

asm manages AWS IAM Identity Center sign-in, named profiles and authenticated
shells. Choose an account and region, then work locally, connect to an EKS
cluster or EC2 instance, or open the AWS Console.

It supports multiple sign-in identities and AWS accounts. Each browser login
uses a disposable Incognito window, and asm checks the resulting identity,
account and role before granting access through its commands.

## Features

- Discover accessible accounts and roles, and save them as friendly AWS profiles.
- Keep separate Identity Center sessions for different usernames and portals.
- Start region-specific shells with your usual aliases and tools, plus a clear
  connection prompt.
- Select EKS clusters and use temporary kubeconfigs without changing your normal
  Kubernetes configuration.
- Connect to running EC2 instances through AWS Systems Manager Session Manager.
- Open independent AWS Console windows for different accounts.
- Inspect cached token expiry, verify access, remove profiles and complete profile
  names from your shell.

## Requirements

asm targets macOS and Linux. Interactive selection requires a terminal.

- [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html)
  with named SSO-session support.
- Google Chrome or Chromium for sign-in and AWS Console windows.
- Bash, Zsh or POSIX `sh` for local profile shells, selected through `$SHELL`.
- [kubectl](https://kubernetes.io/docs/tasks/tools/) to use Kubernetes after
  selecting an EKS cluster.
- The local [Session Manager plugin](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-install-plugin.html)
  for SSM connections. The target instance must already be configured for Session
  Manager, and your role must have permission to connect.

Building from source also requires Git, make and
[Go 1.26 or later](https://go.dev/doc/install).

## Installation

```sh
git clone https://github.com/kloudyuk/asm.git
cd asm
make install
asm version
```

`make install` installs into `GOBIN`, or `$(go env GOPATH)/bin` when `GOBIN`
is unset. Add that directory to your `PATH` if needed. Alternatively, run
`make build` to create `./asm` in the checkout.

Builds made with make include the current Git tag when HEAD is tagged, or `dev`
otherwise, together with the commit SHA. Modified checkouts are marked `-dirty`.
`asm version` works without AWS access or a local Git checkout.

## First-time setup

```sh
asm configure
```

The wizard guides you through:

1. Choosing a saved identity or entering a new Identity Center username.
2. Choosing an existing AWS portal or entering its start URL and Identity Center
   region. A fresh installation has no built-in URL or region defaults.
3. Signing in when necessary. Complete the password and MFA steps in the browser;
   asm verifies the resulting identity.
4. Selecting one account and role from the discovered list.
5. Choosing the workload regions for that account, then the default AWS region
   for this profile.
6. Creating a friendly profile name, or choosing an existing profile to overwrite.
7. Reviewing the settings and complete profile block, then confirming the save.

For example, you could name a development profile `example-dev` and use
`developer@example.com` as its expected identity. All names and IDs in this guide
are illustrative.

Each run configures one role. Run the wizard again to add more profiles; usable
cached sessions are reused. The Identity Center region locates your sign-in
service and is separate from the workload regions where you use AWS services.

Selectors support arrow keys, `/` to filter and Enter to select. In the account
region editor, Space toggles a region, Ctrl+A toggles all regions and Ctrl+R adds
more regions. Esc or Ctrl+C cancels. Save confirmations accept `y`, `yes`, `n`
and `no`, ignoring case, and default to **no**.

Overwriting replaces the selected profile's **entire block**, including its old
settings and comments. Review the preview before saving. Other profiles and the
`default` profile are preserved. Missing configuration directories and files are
created automatically.

You can supply known values to skip the corresponding prompts:

```sh
asm configure \
  --expected-identity developer@example.com \
  --start-url https://example.awsapps.com/start \
  --sso-region us-east-1 \
  --region eu-west-1
```

Here, `--region` sets the new profile's default workload region.
`--force-login` starts a new browser sign-in even when cached tokens are usable.

## Usage

| Command | Purpose |
| --- | --- |
| `asm configure` | Discover a role and create or replace a named profile. |
| `asm <profile>` | Choose a region and start a local AWS shell. |
| `asm <profile> --region REGION` | Start in a specific region without the region selector. |
| `asm <profile> --eks` | Choose a region and EKS cluster, then start a local shell. |
| `asm <profile> --ssm` | Choose a region and running EC2 instance, then connect through SSM. |
| `asm <profile> --web` | Choose a region and open the AWS Console. |
| `asm login <profile>` | Sign in again through the browser and verify the identity. |
| `asm list` | List profiles, effective regions and cached SSO token expiry. |
| `asm list --check` | Also verify access and expected identity with AWS. |
| `asm remove [profile]` | Select or name a profile, review it and confirm removal. |
| `asm version` | Show the binary's build version and commit. |
| `asm completion <shell>` | Generate a shell completion script. |

`--eks`, `--ssm` and `--web` are mutually exclusive. Each supports `--region`
to skip region selection. Running `asm` without arguments shows help; use
`asm <command> --help` for command-specific options. If a profile name matches a
command name, use `asm -- <profile>`.

### Local AWS shells

```sh
asm example-dev
asm example-dev --region eu-west-1
```

asm loads your normal shell setup and sets `AWS_PROFILE`, `AWS_REGION` and
`AWS_DEFAULT_REGION` for the selected connection. Your parent shell is unchanged.
The prompt makes the active connection visible:

```text
example-dev | eu-west-1 >
```

The profile name appears in bold cyan in supported Bash and Zsh terminals.
Set `NO_COLOR=1` to disable color. The prompt identifies the connection selected
through asm; it does not track manual changes to AWS variables or Kubernetes
contexts. Type `exit` to return to your original shell.

### EKS

```sh
asm example-dev --eks --region eu-west-1
```

Choose a cluster from the selected region. asm generates a kubeconfig in a
private temporary directory and sets `KUBECONFIG` for the child shell. Its prompt
includes the cluster:

```text
example-dev | eu-west-1 | example-cluster >
```

Your usual kubeconfig is unchanged. Temporary files are removed when the shell
ends. Discovery requires `eks:ListClusters` and `eks:DescribeCluster`; using the
cluster also requires Kubernetes permissions and network access to its endpoint.

### SSM

```sh
asm example-dev --ssm --region eu-west-1
```

Choose a running EC2 instance, displayed with its Name tag, instance ID and
private IP. asm starts `aws ssm start-session` in the current terminal. The remote
instance provides its shell and prompt; disconnecting returns to the calling
shell.

Discovery requires `ec2:DescribeInstances`. The list contains running instances;
AWS checks SSM availability and permissions when connecting.

### AWS Console

```sh
asm example-dev --web --region eu-west-1
```

asm opens the Console using the verified role in a fresh Chrome or Chromium
Incognito window. Each launch has separate temporary browser data, so different
accounts can remain open independently. This feature requires a named Identity
Center session in the standard AWS partition.

The command returns after browser startup. The Console remains open if you leave
the calling shell; closing its last tab cleans up that browser's temporary data.

### Shortcuts inside an asm shell

Ordinary and EKS shells include these functions:

```sh
eks                       # select a cluster and switch this shell to it
ssm                       # select an instance and connect
web                       # open the AWS Console
eks --region eu-west-1     # use a different region
```

They reuse the current `AWS_PROFILE` and `AWS_REGION` without another region
prompt. `eks` updates the existing shell's kubeconfig, region and prompt; it does
not nest another shell. Your working directory, aliases and shell settings remain
in place. A cancelled or failed switch leaves the connection unchanged.

Disconnecting SSM returns to the same asm shell, and `web` leaves it available.
These functions take precedence over aliases or commands with the same names
inside asm shells. Your shell configuration files are not modified.

## Sessions and profile management

```sh
asm list
asm list --check
asm login example-dev
asm remove example-dev
```

`list` is offline. It shows effective workload regions and cached SSO token state
(`valid`, `expired`, `missing` or `unknown`), with time remaining where available.
An unexpired token alone does not prove that AWS access or the identity is correct.

`list --check` verifies each named SSO profile with AWS. It may refresh tokens but
never opens a browser, and returns a nonzero status if a check fails. `login`
always performs a new browser sign-in. Normal profile access and configure reuse
usable sessions and sign in only when needed.

asm checks the configured account and role exactly, and compares the expected
username ignoring case. Expected identities are recorded by configure. If a
cached session belongs to the wrong user, sign in again with `asm login <profile>`
or `asm configure --force-login`.

`remove` previews the selected profile and asks for confirmation, defaulting to
no. It removes only that profile's block from the AWS config. Shared sessions,
identity preferences, cached tokens and existing shells are retained. The default
profile cannot be removed. Profiles referenced through `source_profile`, or also
present in the shared credentials file, must be resolved separately first.

## Configuration

| File | Contents | Override |
| --- | --- | --- |
| `~/.aws/config` | Standard AWS profiles and SSO sessions | `AWS_CONFIG_FILE` |
| `~/.asm.yaml` | Expected identities, portal metadata and workload regions | `ASM_CONFIG_FILE` |

asm respects `AWS_SHARED_CREDENTIALS_FILE` when reading shared credentials
metadata and never modifies that file. The wizard creates asm preferences;
[config.example.yaml](config.example.yaml) also shows how to set identity pins
for existing profiles.

Workload regions are resolved in this order: account-specific list, optional
global list, then the AWS profile's configured region. The SSO region is never
used as a workload-region fallback. `--region` overrides the choice for one
invocation.

```yaml
sessions:
  developer@example.com:
    expected_identity: developer@example.com
regions: [us-east-1, eu-west-1]  # optional global fallback
accounts:
  "123456789012":
    regions: [eu-west-1]
```

The wizard saves account-specific regions, shared by all profiles for that
account. It does not automatically create a global region list.

Only changed files are saved. Each existing file gets one owner-only backup
beside it, named with the suffix `.asm-backup`, containing the previous contents.
Saving preserves unrelated AWS blocks and detects concurrent edits. Each file is
replaced atomically; updating AWS config and asm preferences together is not a
single filesystem transaction. Backup paths are reported for recovery.

Login windows use disposable browser data and close after authentication.
Passwords and MFA entry remain manual; asm retains AWS tokens in the normal AWS
SSO cache for reuse and refresh. Microsoft sign-in receives an identity hint where
supported. Organization sign-in policies still apply. Other AWS tools use the
shared caches independently of asm's identity checks.

Normal exits clean up temporary shell and browser data; crashes or forced
termination can leave temporary files behind. Configuration backups can contain
sensitive AWS settings, so protect them as you would the original files.

## Shell completion

For Bash, install and load `bash-completion`, then load asm's completions:

```sh
source <(asm completion bash)
```

For Zsh, initialize its completion system and load the generated script:

```sh
autoload -Uz compinit
compinit
source <(asm completion zsh)
```

Add the appropriate setup to your shell configuration to persist it. Profile
completion works for `asm <profile>`, `asm login <profile>` and
`asm remove <profile>`, reads the AWS config offline, and picks up new profiles
without a new build. See `asm completion --help` for other completion targets.

## Development

All Go source, tests and module files live in `src/`. From the repository root:

```sh
go -C src test ./...
go -C src test -race ./...
go -C src vet ./...
go -C src build ./...
git diff --check
```

Tests use synthetic AWS responses, fake browser commands and temporary
configuration files and token caches. They do not require a live AWS sign-in.
