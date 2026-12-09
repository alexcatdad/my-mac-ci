# Changelog

All notable changes are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions are CalVer
`vYYYY.MM.DD.N`.

## [Unreleased]

### Added

- Menu-bar app for ephemeral Linux arm64 GitHub Actions runners, with login Keychain authentication, per-label health, isolation results and opt-in notifications.
- Resource-aware scheduling, live configuration reload and controls to finish or stop active jobs before quitting.
- Running-jobs list, per-label queue and configuration view in the panel, `mmc status`, and a per-label **Accept jobs** switch that survives restarts.
- The helper applies edits to `config.json` by itself; `mmc reload` reports the outcome and the panel shows a configuration that could not be applied.
- The helper log is written to `helper.log` in the helper's private directory; the app used to discard it.
- The app, `mmc`, `mmc-helper` and `mmc status` report their version; release builds embed the CalVer release.
- Boot firewall registration, a digest-pinned image builder and a project onboarding skill.

### Fixed

- MMC's own probe and job VMs no longer invalidate the isolation pass when they attach to a bridge that already exists. Notifications for interfaces proven to be MMC's (VM links, and the host bridges that carry the container runtime's networks) are attributed even when the interface was not just created. The log names the key that invalidated a pass.
- The isolation check pulls its digest-pinned probe image when the local image store no longer has it. A missing image used to leave every check inconclusive and runner starts paused until someone pulled it by hand.
- A link-quality reading on a physical interface no longer invalidates the isolation pass. It fired about every minute and kept runner starts paused most of the time.
- Network notifications for an interface that is down or has no routable address, such as a switched-off USB modem, no longer invalidate the isolation pass. An interface that was active before or after the change still does.
- Finish jobs and quit now shows "Quitting when the running jobs finish" in the panel with **Cancel Quit** and **Stop Jobs and Quit**, and choosing Quit again while waiting asks what to do instead of being ignored.

### Changed

- The isolation pass refreshes in the background after 50 minutes instead of pausing runner starts when it expires, and the log records why each re-check ran.
- Starting or stopping MMC's own job VMs no longer invalidates the isolation pass: their host links are attributed from the container runtime's inventory. Any other interface or network change still triggers a re-check.
