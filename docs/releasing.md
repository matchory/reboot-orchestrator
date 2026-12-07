# Releasing

## How a release is made

Pushing a tag `vX.Y.Z` runs [`.github/workflows/release.yml`](../.github/workflows/release.yml).
Only plain versions do: a prerelease tag such as `v1.2.0-rc.1` is not
released.

1. The whole of [`ci.yml`](../.github/workflows/ci.yml) runs first.
2. The `release` job, in the `release` environment, runs goreleaser
   (configured in [`.goreleaser.yaml`](../.goreleaser.yaml)): it builds the
   core and contrib packages for amd64 and arm64 and the core tarballs, and
   creates the GitHub Release with them and `checksums.txt` as a draft.
   Published releases are immutable here (an organization setting), so
   nothing can be attached to one afterwards. The job also uploads the `.deb`
   files as the run artifact `debs`. It has no `id-token` permission, so it
   can't sign provenance.
3. The `attest` job calls `deb.matchory.net`'s reusable
   [`attest.yml`](https://github.com/matchory/deb-repository/blob/main/.github/workflows/attest.yml),
   which signs the build provenance of each `.deb` in `debs`. The apt
   repository accepts provenance from that workflow only, so this repository
   never attests its `.deb` files itself.
4. The `publish-release` job attests the tarballs and `checksums.txt` as this
   workflow, then publishes the draft.
5. The `publish-deb` job sends the Release's `.deb` files to
   `deb.matchory.net` with
   [`matchory/deb-repository/publish`](https://github.com/matchory/deb-repository/tree/main/publish).
   The publisher downloads them from the published Release, checks each
   one's attestation and adds it to the `noble` and `resolute` suites. It
   accepts only the workflow file that called `attest`, at a protected
   version tag, so this job stays in `release.yml`. Its limits: 32 MiB per
   `.deb`, 48 MiB and 32 files per publish; 0.1.1's 20 packages are 39.4 MiB.

The docs site is not part of a release: [`pages.yml`](../.github/workflows/pages.yml)
deploys it from `main` whenever the docs change.

Versions follow semantic versioning; the package version is the tag without
the `v`. The public API (configuration keys, the hook contract, unit, target
and metric names) is frozen from `v1.0.0`.

Every push and pull request runs `ci.yml` without publishing anything. Its
`integration` job also builds snapshot packages and installs every one of
them with apt in each distribution's test container.

To cut a release, from an up-to-date `main`:

```sh
git tag -s vX.Y.Z -m vX.Y.Z
git push origin vX.Y.Z
```

### When a release job fails

- **`release`** (goreleaser): if it got as far as creating the GitHub
  Release, delete that draft, keeping the tag, then re-run the workflow's
  failed jobs. Otherwise just re-run them.
- **`attest`** or **`publish-release`**: re-run the failed jobs. The Release
  stays a draft until `publish-release` succeeds.
- **`publish-deb`**: re-run only that job. The publisher reports a package
  it already has as unchanged, so a retry is safe. It refuses a package
  whose version it has with another digest (409): ship a new version then.

## The apt repository

The packages are published to Matchory's apt repository at
`deb.matchory.net`, run from
[matchory/deb-repository](https://github.com/matchory/deb-repository): its
README lists the requirements a release must meet, its key and how that key
is rotated. This repository holds no signing key. A new contrib package needs
a name starting with `reboot-orchestrator-`, the only names the publisher
accepts from this repository.

## Publication

The repository stays private, with no tag, Release or Pages site, until it
is published. At publication, in this order:

1. **Container jobs.** The `integration` jobs already run on arm64 runners
   for the private repository; nothing to switch on.
2. **Make the repository public.** The `e2e` job in `ci.yml` is gated on the
   repository not being private, so it switches on by itself. Wait for it to
   pass once on `main` before the first tag; expect its first runs to need
   fixes. Under *Settings → Advanced Security*, enable *Private vulnerability
   reporting*: [`SECURITY.md`](../SECURITY.md) sends reporters there.
3. **Pages.** Under *Settings → Pages*, set the source to *GitHub Actions*.
   The deploy job of `pages.yml` is gated on the repository not being
   private, so it switches on by itself; run `pages.yml` once by hand to
   publish the site.
4. **The `release` environment**, under *Settings → Environments*, with
   *Deployment branches and tags* set to one tag rule `v*`.
5. **A tag ruleset.** Under *Settings → Rules → Rulesets*, a tag ruleset
   targeting `v*` that restricts creation, update and deletion to the
   maintainers (bypass list), so no one else can push a release tag and reach
   the `release` environment. `deb.matchory.net` refuses a publish from an
   unprotected tag.
6. **The first tag.** Push a signed tag `v0.1.0`. Check the Release, then
   install from the apt repository on a test host following the README.
