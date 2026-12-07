# Code Signing Policy

Free code signing provided by [SignPath.io](https://signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).

## Team Roles

| Role | GitHub Handle | Responsibilities |
| :--- | :--- | :--- |
| **Authors / Committers / Reviewers** | `@arkgnan` | Author, commit, and review changes in `arkgnan/tracesnap` |
| **Approvers** | `@arkgnan` | Authorize code signing requests and publish signed releases |

## Build & Signing Process

Official Windows binaries (`tracesnap.exe` inside the portable ZIP and `*-installer.exe` NSIS installer) are built exclusively on GitHub-hosted `windows-latest` runners via [`.github/workflows/release.yml`](.github/workflows/release.yml) from tagged commits in `https://github.com/arkgnan/tracesnap`.

Build outputs are uploaded as standard GitHub Actions workflow artifacts and submitted to SignPath via `signpath/github-action-submit-signing-request@v3` so every signed release is cryptographically traceable to its source commit and build workflow.

## Privacy Policy

- **100% Local-First Inspection:** TraceSnap does **not** collect telemetry, usage analytics, crash reports, or personal user data, and never uploads inspected web pages, DOM snapshots, network logs, screenshots, or screen recordings to any external server.
- **Optional Outbound Network Requests:** TraceSnap only initiates external HTTPS requests when explicitly checking public GitHub Releases/Roadmap Issues (`api.github.com/repos/arkgnan/tracesnap/...`) or when the user chooses to download missing local third-party tools (`adb`, `scrcpy`, `ffmpeg`) from their official upstream distributions.
