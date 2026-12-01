# Releasing

Tagging a release is a maintainer decision. This file does not create a tag,
publish a GitHub Release, or change repository settings. Pushing an annotated
`vMAJOR.MINOR.PATCH` tag is the publish step. [The release
workflow](.github/workflows/release.yml) then checks that commit and opens the
GitHub Release.

Nothing else is published. The module has no binaries and no package registry
entry. `go get` reads the tag from this repository.

Versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
`v0.1.0` is the first supported API. After that tag, exported names, struct
tags, environment-variable names, sentinel errors, and the startup and
shutdown rules are compatibility commitments. Settle the API review in the
pull request that added this file before cutting that tag.

## Before the tag

1. Put any API changes on `main` first. The tagged commit is the release.
2. In `CHANGELOG.md`, replace the draft heading

   ```markdown
   ## [0.1.0] - Unreleased
   ```

   with the release date:

   ```markdown
   ## [0.1.0] - YYYY-MM-DD
   ```

   The workflow rejects a heading that is still `Unreleased`, a heading with
   no notes under it, and a date that is not a real calendar day. Leave work
   that did not ship under `## [Unreleased]`.
3. On that commit, run the same checks CI runs:

   ```bash
   go test -race -count=1 ./...
   go vet ./...
   golangci-lint run
   ```

   CI runs the race tests and `go vet` on Go 1.26 and 1.27, and golangci-lint
   on Go 1.27. One of those toolchains is enough locally.
4. Merge to `main` and wait until the CI workflow on that commit is green.
   CI runs on a push to `main`. It does not run on the tag. The release
   workflow does not start a second test run. It requires the existing CI
   workflow (`.github/workflows/ci.yml`) for that commit to have succeeded.

Do not push the tag against a commit whose CI run failed. A pushed tag should
not be moved, so a red commit would spend the version number.

## Cutting the tag

From a clean checkout of that `main` commit:

```bash
git checkout main
git pull --ff-only origin main
git tag -a v0.1.0 -m "v0.1.0"
git push origin v0.1.0
```

The name is `v` plus `MAJOR.MINOR.PATCH`, with no prerelease suffix and no
leading zeros. The changelog heading uses the same numbers without the `v`.
Use an annotated tag. Later patch releases repeat these steps with the next
number.

The tag push is the publish step. The workflow then:

- runs for any `v*` tag, and stops without a release unless the name is
  `vMAJOR.MINOR.PATCH`
- stops unless the tagged commit is the checkout and is contained in
  `origin/main`
- waits up to 5 minutes for a CI run to appear, then up to 30 minutes for it
  to finish. The latest CI run for that commit must be a success. A missing
  or failed run does not create a release
- reads the dated `## [X.Y.Z]` section of `CHANGELOG.md` and creates the
  GitHub Release with those notes

`gh release create` is called with `--verify-tag`, so the workflow will not
create a git tag itself.

If the job fails before a release exists, fix `main`, wait for CI, and tag a
new patch version. Do not delete or move the tag that was already pushed.
Re-run the workflow from the Actions tab only when it failed before creating
the release and the tag still points at the commit you want. A second run
after the release exists fails, because the workflow will not overwrite it.

## After the tag

From outside this repository, with a supported Go toolchain:

```bash
go get "$(awk '/^module / {print $2; exit}' /path/to/checked-out/go.mod)@v0.1.0"
```

Or, from a checkout of the module:

```bash
go get "$(go list -m)@v0.1.0"
```

That should select `v0.1.0`, not a pseudo-version. The GitHub Release for
that tag should show the changelog section, including the fixed bugs and the
limitations.

## Not done here

These stay proposals. The workflow does not change them:

- Cutting `v0.1.0` itself.
- Immutable releases, so a published tag and its release cannot be edited.
- Branch protection that requires the CI workflow before merging to `main`.
  The release check assumes the commit on `main` already ran CI.
- The repository Actions setting that caps the workflow token. This workflow
  asks for `contents: write` (to create the release) and `actions: read` (to
  see the CI run). A repository capped at read-only tokens will refuse the
  release until that cap allows those permissions.
