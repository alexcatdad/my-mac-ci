# MMC (My Mac CI)

[![CI on main](https://github.com/alexcatdad/my-mac-ci/actions/workflows/ci.yml/badge.svg?branch=main&event=push)](https://github.com/alexcatdad/my-mac-ci/actions/workflows/ci.yml?query=branch%3Amain+event%3Apush)

MMC is a macOS menu bar app that uses your Apple Silicon Mac to run Linux arm64 GitHub Actions jobs. It starts a fresh Apple container VM when a job is queued and removes it after the job finishes.

[Project page](https://alexcatdad.github.io/my-mac-ci/) · [Testing and coverage](#testing-and-coverage) · [Spec](docs/SPEC.md) · [MIT license](LICENSE)

## Getting started

MMC is available as source. To run jobs you need an Apple Silicon Mac with macOS 26 or later, Apple's `container` CLI, a GitHub App installed on the repositories you want to serve, and a registry for your runner images. To build from source, you also need Xcode with Swift 6, Go 1.27.4, and Task.

From a Terminal window:

```sh
git clone https://github.com/alexcatdad/my-mac-ci.git
cd my-mac-ci
task dev:app
```

1. The development bundle is at `macos/.build/dev/MMC Dev.app`. Build the image CLI and Linux arm64 isolation probe with `task build:cli` and `task build:probe`. Run `task check` for local verification with `golangci-lint` installed.
2. Start Apple `container` with `container system start`. Configure `~/.config/mmc/config.json` with global CPU and memory limits, the repositories and labels to serve, and the isolation probe. Set up the GitHub App credentials in Application Support and the login Keychain. See [configuration](docs/SPEC.md#configuration) and [credential storage](docs/SPEC.md#secrets).
3. Follow the [repository onboarding skill](skills/mmc-image/SKILL.md) to build and push a runner image, pin its digest in MMC, and point a workflow job at the configured label.
4. Set up the job network and firewall as described in the [network spec](docs/SPEC.md#network). For the signed app's firewall setup, see [Run a signed bundle](#run-a-signed-bundle). Open the development app with `open "macos/.build/dev/MMC Dev.app"` and confirm that the isolation self-check passes in its menu bar panel.

After setup, open the menu bar panel. Look for **Dispatch service running** and **Network isolation Passed**. An **Idle** label is ready for queued work.

<img src="docs/images/mmc-panel.png" width="340" alt="MMC panel showing the dispatch service running, an idle example runner label, and a passed network isolation check.">

*Example panel with synthetic job data.*

## Architecture and limits

The Swift menu bar app supervises a Go helper in your login session. The helper listens for jobs through a GitHub Actions scale set per repository and label. It starts runners as demand and the configured CPU and memory limits allow. See [architecture](docs/SPEC.md#architecture) and [scaling](docs/SPEC.md#scaling-actionsscaleset).

- Jobs run on Linux arm64. MMC requires an active macOS login session, including after a reboot.
- The network self-check must pass before new runners can start. Concurrent jobs on MMC's shared network can communicate with each other. See the [network isolation details](docs/SPEC.md#network).

## Run a signed bundle

If you build a signed and notarized bundle, use these steps to run it.

1. Place the notarized `MMC.app` in `/Applications`. Quit any development copy before opening it. If jobs are active, choose **Finish jobs and quit** to let them finish.
2. Open MMC. It reads the repo and label definitions from `~/.config/mmc/config.json`. The release includes the Linux arm64 isolation probe at `/Applications/MMC.app/Contents/Resources/mmc-probe`, suitable for the config's `isolation.probeBinary`.
3. MMC reads the GitHub App IDs from its Application Support folder and the private key from the login Keychain. If macOS needs your approval, click **Try Again** in MMC. The Keychain prompt identifies the signed app.
4. Open MMC Settings and choose **Enable Firewall at Boot**. Approve the background item in System Settings when requested. Enable **Launch at login** if MMC should start serving jobs automatically after you log in.
5. Check the isolation result and each label's last GitHub contact in the panel. After editing the config, MMC applies it on its own within a couple of seconds once the file stops changing; `mmc reload` checks the file and waits until MMC has applied it, and Reload Configuration in the panel does the same by hand. Notifications are optional and sound is off by default.

The bundled image CLI is at `/Applications/MMC.app/Contents/Helpers/mmc`. Project onboarding and configuration are described in the [image skill](skills/mmc-image/SKILL.md) and the [spec](docs/SPEC.md).

## See what is running

The panel footer and Settings show the app's version (the CalVer release, or "dev" for a development bundle), and name the helper's version when it differs. In a terminal, `mmc --version` and `mmc-helper --version` print theirs, and `mmc status` shows the running helper's. To tell two copies of MMC.app apart, run `/Applications/MMC.app/Contents/Helpers/mmc --version` on each.

The panel lists running jobs, each label's queue and the limits in use, with an **Accept jobs** switch per label (off: no new runners for that label, running jobs finish). From a terminal, `/Applications/MMC.app/Contents/Helpers/mmc status` prints the same view, and `status -json` prints the raw snapshot. The switch is remembered across restarts and never edits `config.json`.

## Configuration edits apply themselves

The helper watches `~/.config/mmc/config.json`. A change that is valid is applied within a few seconds, with the same rules as Reload Configuration (running jobs finish; see [reload](docs/SPEC.md#configuration)). A change that is not valid is not applied: the panel shows why, and the old configuration keeps running. `mmc reload` prints the outcome from a terminal.

## Helper log

The helper writes its log to `~/Library/Application Support/my-mac-ci/helper.log` (owner-only, 1 MB, one previous file `helper.log.1`). It records why each isolation re-check ran and which targets were not a pass, never credentials, workflow or job names. Follow it with `tail -f ~/Library/Application\ Support/my-mac-ci/helper.log`.

## Review runner sizes

Run `/Applications/MMC.app/Contents/Helpers/mmc sizing review` to see how much CPU and memory each workload used. MMC samples active jobs and keeps summaries locally. The review groups jobs by workload, triggering event, image digest, and allocation, so an aggregate check has a separate baseline from a build on the same label. The affected packages in a pull request can still vary by change.

To identify a particular workload, pass its workflow path and GitHub job display name, for example `sizing review -workflow .github/workflows/ci.yml -job fast`.

Review a workload after 35 successful runs with sufficient sample coverage. Use sustained CPU demand, sampled memory peaks, failures, and elapsed time to choose a change. Apply an approved allocation in the label’s configuration and reload MMC. New jobs use the updated allocation and start a fresh baseline.

## Testing and coverage

Run `task check COVERAGE=1` to run the local gate and generate coverage profiles. For the published numbers, open the latest successful [CI run on main](https://github.com/alexcatdad/my-mac-ci/actions/workflows/ci.yml?query=branch%3Amain+event%3Apush+is%3Asuccess). Its summary reports Go **statement coverage** and Swift app **line coverage** separately.

## Help and contributions

For setup questions or bugs, [open an issue](https://github.com/alexcatdad/my-mac-ci/issues). To propose a change, see the [contributing guide](CONTRIBUTING.md). For suspected vulnerabilities, follow the [private reporting instructions](SECURITY.md#reporting-a-vulnerability).

## Maintainer releases

The release tasks require a maintainer's local release-tools v0.4.1 installation, a Developer ID Application identity, and an Apple notary profile configured for `my-mac-ci`. Run `task release:check` for preflight and `task release:prepare` to build, sign, notarize and staple a local release. `task release` publishes the prepared release.
