# Releasing go-anything

Releases are cut from a tag. The tag triggers `.github/workflows/release.yml`, which runs goreleaser.
Homebrew and other package managers are out of scope for now.

## Before you tag

1. Work from an up-to-date `main` with a clean tree.
2. Run the local gates and make sure they pass: `make lint test race cover`.
3. Run the hygiene test on its own: `go test ./internal/hygiene`. It must be green. It checks the
   public files, links, license text, module path and Go version.
4. Confirm CI is green on the commit you plan to tag.
5. Check that `docs/STATUS.md` and the README describe what the release really does.
6. If goreleaser is installed, run `goreleaser check`, then a dry run that writes outside the repo:
   `goreleaser release --snapshot --skip=publish --clean --dist "$TMPDIR/go-anything-dist"`.
   Expect six archives (linux, darwin, windows, each for amd64 and arm64) and a `checksums.txt`.

## Tag

Pick a semantic version, `vMAJOR.MINOR.PATCH`. Create an annotated tag on the release commit and push
the tag. Only the tag push starts the release; pushing `main` does not.

```
git tag -a v0.1.0 -m "v0.1.0"
git push origin v0.1.0
```

## What the workflow does

- Checks out the full history (the changelog needs it).
- Installs Go from `go.mod`.
- Runs `goreleaser release --clean` with `contents: write` permission.
- Builds with `CGO_ENABLED=0` and `-trimpath`, and stamps the version through
  `internal/brand.Version`.
- Publishes the archives, `checksums.txt` and a changelog to the GitHub release.

## After the workflow finishes

1. Open the GitHub release and check it lists six archives plus `checksums.txt`.
2. Download one archive and verify it against the checksum file:
   `shasum -a 256 -c checksums.txt --ignore-missing`.
3. Unpack it, run `go-anything version`, and confirm it prints the tag you pushed.
4. Skim the generated changelog and edit the release notes by hand if they read badly.

## If it goes wrong

- A failed workflow before publishing: fix the cause, delete the tag on the remote and locally, and tag
  again on the fixed commit.
- A bad release already public: do not reuse the version. Mark the release as a pre-release or
  withdraw it, fix forward, and ship the next patch version.
