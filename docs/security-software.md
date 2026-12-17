# Correlux and security software

Endpoint protection (antivirus, EDR, macOS privacy controls, Windows
Controlled folder access) watches for programs that read credential files and
for programs that write executables. Correlux reads a kubeconfig, and its
updater replaces a binary, so it meets both descriptions. This page lists
everything Correlux touches on the machine it runs on, so that a rule can be
written for it instead of the tool being blocked or, worse, the scanner being
switched off.

## What Correlux reads

| Path | When | Why |
|------|------|-----|
| `$KUBECONFIG`, or `~/.kube/config` (`%USERPROFILE%\.kube\config`) | every start, and on "Reload kubeconfig" | contexts, clusters and credentials |
| files the kubeconfig refers to (certificates, keys, token files) | when a cluster is contacted | authentication |
| `~/.config/correlux/config.yaml` (`%APPDATA%\correlux\config.yaml`) | every start | optional configuration |
| `~/.config/correlux/update.json` | every start | the remembered answer of the daily release check |

## What Correlux writes

| Path | When |
|------|------|
| `~/.config/correlux/config.yaml` | only when you save a fleet selection or an investigation from the UI |
| `~/.config/correlux/update.json` | at most once a day, unless `update.check: false` or `airGapped: true` |
| a `.yaml` file in the temp directory | while `$EDITOR` is open on an object or on Helm values; removed afterwards |
| a file you name | "Export the visible investigation report"; never overwrites |
| the `correlux` binary itself, via a `.correlux-update-*` directory next to it | only `correlux update`, after you answered yes |

Correlux never writes to `~/.kube`. One exception is not Correlux's own
doing: a kubeconfig that uses the legacy `oidc` auth provider has its
refreshed token written back by the Kubernetes client library, exactly as
`kubectl` does it.

Nothing is written to `~/.local`. If a scanner reports Correlux there, the
binary is installed in `~/.local/bin` and what it saw is `correlux update`
replacing it; use your package manager instead, or allow that one path.

## Programs Correlux starts

| Program | When |
|---------|------|
| the credential helper named in your kubeconfig (`kubelogin`, `aws`, `gke-gcloud-auth-plugin`, …) | when a cluster is contacted; started by the Kubernetes client library, as `kubectl` does |
| `helm` | only for the Helm views and operations |
| `kubectl` | only from the kubectl prompt (`:`) and its Tab completion |
| `$EDITOR` | only for "edit" |
| `cosign` | only `correlux update`, to verify the release signature, when installed |

`helm` and `kubectl` are pointed at your kubeconfig files through the
`KUBECONFIG` environment variable and at the session's context by flag.
Credentials are not copied, not written to a temporary file and not passed as
arguments. Earlier releases wrote a temporary kubeconfig containing the
selected context's credentials for every Helm call; that is the behaviour most
likely to have been flagged, and it is gone ([ADR 36](adr/0036-kubectl-prompt-and-named-kubeconfig.md)).

## Network

The API servers of the contexts you open, and one unauthenticated request a
day to GitHub's release feed for this repository
([ADR 21](adr/0021-update-check.md)). `airGapped: true` removes the second.

## When a read is refused

Correlux then says so at start and in `correlux doctor`:

```
correlux: load kubeconfig: … permission denied
  Correlux may not read the kubeconfig. Check the file's owner and mode first. If those are
  right, security software is refusing the read: allow /usr/local/bin/correlux to open that file …
```

What to allow, by platform:

- **macOS.** A kubeconfig in the home directory is not behind a privacy
  prompt. One kept under Desktop, Documents, Downloads, iCloud Drive or on a
  network volume is: allow the *terminal application* you run Correlux in
  under System Settings → Privacy & Security → Files and Folders, because
  macOS attributes the access to the terminal, not to Correlux. The release
  binaries are not notarised yet; Homebrew removes the quarantine attribute, a
  manual download needs `xattr -d com.apple.quarantine ./correlux`.
- **Windows.** Windows Security → Virus & threat protection → Ransomware
  protection → Allow an app through Controlled folder access, and add
  `correlux.exe`. The binaries carry no Authenticode signature yet, so
  SmartScreen asks on first run.
- **Managed EDR.** Give your security team this page and the release's
  checksum. A rule that allows the signed-by-checksum binary to read the
  kubeconfig and to start `kubectl`, `helm` and your credential helper covers
  everything above.

Before allowing anything, verify that the binary is the published one:
[verifying a release](verifying-releases.md).

## What would help further

Apple notarisation and Windows Authenticode signing need paid certificates and
are not in place. Until they are, an unsigned binary that opens a credential
file will be judged by its behaviour alone, which is why that behaviour is
written down here.
