# GitHub Action

The root `action.yml` is a composite action. It downloads the go-anything release archive for the
runner's OS and CPU, checks it against the release's `checksums.txt`, puts the binary on `PATH`, and
runs `go-anything gate` on each unit. It can also run `diff` before the gate and `report` after it.

## Usage

```yaml
- uses: actions/checkout@v4
- uses: bakhod1r/go-anything@v0.1.0
  with:
    version: v0.1.0
```

By default every directory directly under `go/` is treated as a unit. The step fails when any unit
fails its gate, after all units have been tried.

## Inputs

| Input | Default | Meaning |
|---|---|---|
| `version` | `latest` | Release tag to install. Pin a tag in CI. |
| `repository` | `bakhod1r/go-anything` | Repository that publishes the archives (change it for a fork). |
| `working-directory` | `.` | Where the commands run. |
| `units` | empty | Unit directories, one per line, relative to `working-directory`. Empty means `go/*`. |
| `run-diff` | `false` | Run `diff` on each unit before its gate. |
| `run-report` | `false` | Run `report` on each unit after its gate (a report failure is a warning). |
| `extra-args` | empty | Appended to every `gate` call, split on spaces (for example `--accept-dropped 2`). |
| `diff-args` | empty | Appended to every `diff` call. |
| `binary-path` | empty | Use a prebuilt binary and skip the download. Used by the self-test. |
| `token` | `github.token` | Token for `gh release` calls. |

## Outputs

| Output | Meaning |
|---|---|
| `verdict` | `pass` or `fail` |
| `failed-units` | Space separated units that failed |
| `version` | Version that ran (`local` with `binary-path`) |

## Permissions

The action only reads. Give the job `contents: read` and nothing more. The token is used to download
public release assets, so a private fork also needs `contents: read` on the repository that owns the
releases. `report` writes under the unit directory in the runner's workspace; upload it with
`actions/upload-artifact` if you want to keep it.

## Supported runners

Linux, macOS and Windows, on amd64 and arm64, matching the release archives. The step uses `bash`,
`gh`, `tar` or `unzip`, and `sha256sum` or `shasum`, all present on GitHub-hosted runners. The
language toolchains the units need (Node, Python, PHP and so on) are yours to install; the gate
replays recorded cases against the port and, depending on the unit, may run the original.

## Pinning by SHA

Tags can move. For a supply-chain-safe setup, pin the action to a full commit SHA and keep the
readable tag in a comment, and pin `version` to a tag too. The binary is then verified against the
checksum list published with that tag.

```yaml
- uses: bakhod1r/go-anything@0123456789abcdef0123456789abcdef01234567 # v0.1.0
  with:
    version: v0.1.0
```

Note that `checksums.txt` comes from the same release as the archive, so it detects corruption and
a mismatched upload, not a compromised release. Pinning the SHA of the action and the tag together
is what limits that risk.

## Example workflow

```yaml
name: port-gate

on:
  pull_request:
  push:
    branches: [main]

permissions:
  contents: read

jobs:
  gate:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-node@v4
        with:
          node-version: 22
      - id: gate
        uses: bakhod1r/go-anything@v0.1.0
        with:
          version: v0.1.0
          units: |
            go/slug
            go/colors
          run-diff: "true"
          run-report: "true"
      - if: always()
        uses: actions/upload-artifact@v4
        with:
          name: reports
          path: go/*/report/
      - if: failure()
        run: echo "failed units: ${{ steps.gate.outputs.failed-units }}"
```

## Self-test

`.github/workflows/action-selftest.yml` builds the binary from source and runs the action with
`binary-path`, so the run and failure handling are exercised without a release. Trigger it by hand
with a release tag to also exercise the download and checksum path.
