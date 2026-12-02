# Releasing

## How a release is made

Pushing a tag `vX.Y.Z` runs [`.github/workflows/release.yml`](../.github/workflows/release.yml).
Only plain versions do: a prerelease tag such as `v1.2.0-rc.1` is not
released.

1. The whole of [`ci.yml`](../.github/workflows/ci.yml) runs first.
2. In the `release` environment, goreleaser (configured in
   [`.goreleaser.yaml`](../.goreleaser.yaml)) builds the core and contrib
   packages for amd64 and arm64 and the core tarballs, and creates the GitHub
   Release with them, `checksums.txt` and its signature `checksums.txt.asc`,
   as a draft: published releases are immutable here (an organization
   setting), so nothing can be attached to one afterwards.
3. The `apt-repo` job, also in the `release` environment, builds the apt
   repository from the newest releases' packages (how many
   is set in `release.yml`), downloaded from GitHub Releases, so that the
   repository still carries the older versions.
   [`scripts/build-apt-repo.sh`](../scripts/build-apt-repo.sh) writes
   `pool/main/`, `dists/stable/` and the signed `InRelease` and `Release.gpg`,
   and exports the public key as `reboot-orchestrator-archive-keyring.gpg`.
   The job attaches the whole repository to the draft as
   `apt-repository.tar.gz`, then publishes the Release.
4. The `pages` job runs [`pages.yml`](../.github/workflows/pages.yml): it
   builds the docs site from the default branch and unpacks the newest
   Release's `apt-repository.tar.gz` under `apt/`
   ([`scripts/fetch-apt-repo.sh`](../scripts/fetch-apt-repo.sh)), then deploys
   both: the site at `https://matchory.github.io/reboot-orchestrator/`, the
   apt repository at `…/apt/`. A deploy replaces the whole site, so every
   deploy carries both; that is also why `pages.yml` runs on every docs change
   on `main`. It never holds the signing key: the archive is signed already.

Versions follow semantic versioning; the package version is the tag without
the `v`. The public API (configuration keys, the hook contract, unit, target
and metric names) is frozen from `v1.0.0`.

Every push and pull request runs `ci.yml` without publishing anything. Its
`integration` job also builds snapshot packages, builds an apt repository
from them signed with a key generated for the job, and installs every package
from it with apt in each distribution's test container.

To cut a release, from an up-to-date `main`:

```sh
git tag -s vX.Y.Z -m vX.Y.Z
git push origin vX.Y.Z
```

### When a release job fails

- **`release`** (goreleaser): if it got as far as creating the GitHub
  Release, delete that Release, keeping the tag, then re-run the workflow's
  failed jobs. Otherwise just re-run them.
- **`apt-repo`**: re-run only that job. The Release stays a draft until the
  job succeeds; it rebuilds the repository and publishes the Release.
- **`pages`**: re-run only that job. The Release stands; the job redeploys
  the site with it.
  `pages.yml` can also be run by hand (*Run workflow*), which redeploys the
  site with the newest archive.

## The release key

A dedicated key signs the apt repository and `checksums.txt`:

- an **ed25519 primary key** for certification only, kept offline. Its secret
  lives in a Bitwarden secure note and nowhere else;
- an **ed25519 signing subkey** that expires after 2 years. Only this
  subkey's secret goes to GitHub.

The fingerprint in the README and in
[`guides/install-and-upgrade.md`](guides/install-and-upgrade.md) is the
primary key's. apt checks signatures against
the keyring hosts downloaded, so every change to the key below reaches hosts
only once they download the keyring again.

### Generating it

On an offline machine, in a throwaway keyring:

```sh
export GNUPGHOME="$(mktemp -d)"
gpg --batch --passphrase '' --quick-generate-key \
  'reboot-orchestrator release key <EMAIL>' ed25519 cert never
FPR=$(gpg --list-keys --with-colons | awk -F: '/^fpr:/ {print $10; exit}')
gpg --batch --passphrase '' --quick-add-key "$FPR" ed25519 sign 2y

gpg --armor --export-secret-keys "$FPR" >primary-secret.asc
gpg --armor --export-secret-subkeys "$FPR" >signing-subkey-secret.asc
echo "$FPR"
```

The keys have no passphrase: the workflow signs without a prompt, and the
primary key's protection is the Bitwarden note.

1. Store `primary-secret.asc`, the revocation certificate gpg wrote to
   `$GNUPGHOME/openpgp-revocs.d/`, and the fingerprint in a Bitwarden secure
   note.
2. Put `signing-subkey-secret.asc` into the `release` environment's secret
   `RELEASE_SIGNING_KEY` (below).
3. Delete both files and `$GNUPGHOME`.

### The `release` environment

In the repository's settings, under *Environments*, create `release`:

- **Deployment branches and tags:** selected branches and tags, with one tag
  rule `v*`, so only release tags can use the key.
- **Secret** `RELEASE_SIGNING_KEY`: the exported signing subkey,
  `gpg --armor --export-secret-subkeys` output, never the primary key.
- **Variable** `RELEASE_KEY_FINGERPRINT`: the primary key's fingerprint. gpg
  picks the signing subkey from it, and the apt repository's keyring is
  exported by it.

### Renewing the signing subkey

Well before the subkey expires (hosts must fetch the renewed keyring in time),
on the offline machine, in a fresh keyring:

```sh
export GNUPGHOME="$(mktemp -d)"
gpg --import primary-secret.asc          # from Bitwarden
FPR=$(gpg --list-keys --with-colons | awk -F: '/^fpr:/ {print $10; exit}')
# The newest signing subkey that is not revoked, expired or invalid.
signing_subkey() {
  gpg --list-keys --with-colons --with-subkey-fingerprints "$FPR" |
    awk -F: '/^sub:/ {s = ($12 ~ /s/ && $2 !~ /[rei]/); next} s && /^fpr:/ {f = $10} END {print f}'
}
SUBKEY_FPR=$(signing_subkey)
gpg --quick-set-expire "$FPR" 2y "$SUBKEY_FPR"
gpg --armor --export-secret-keys "$FPR" >primary-secret.asc
gpg --armor --export-secret-subkeys "$SUBKEY_FPR!" >signing-subkey-secret.asc
```

The `!` exports only that subkey. Replace the Bitwarden note's key with the
new `primary-secret.asc`, and `RELEASE_SIGNING_KEY` with the new subkey
export. The next release serves the renewed keyring; cut one if none is due.
Hosts then download the keyring again (the `curl` step of the README's
install); the fingerprint stays the same. Delete the files and `$GNUPGHOME`.

### Rotating the signing subkey

To replace the subkey, for instance when its secret may have leaked: import
the primary key and define `FPR` and `signing_subkey` as above, then add the
new subkey:

```sh
OLD_SUBKEY_FPR=$(signing_subkey)
gpg --batch --passphrase '' --quick-add-key "$FPR" ed25519 sign 2y
NEW_SUBKEY_FPR=$(signing_subkey)
gpg --edit-key "$FPR"
```

gpg has no non-interactive command to revoke a subkey (`--quick-revoke-sig`
revokes signatures, not keys), so revoke the old one at the `gpg>` prompt:

1. `key <OLD_SUBKEY_FPR>` selects the old subkey (it is marked with `*`).
2. `revkey`, and answer `y` to "Do you really want to revoke this subkey?".
3. The reason: `1` (key has been compromised) after a leak, `2` (key is
   superseded) otherwise. An empty line for the description, then `y`.
4. `save`.

Then export:

```sh
gpg --armor --export-secret-keys "$FPR" >primary-secret.asc
gpg --armor --export-secret-subkeys "$NEW_SUBKEY_FPR!" >signing-subkey-secret.asc
```

Update the Bitwarden note and `RELEASE_SIGNING_KEY`, cut a release, and have
hosts download the keyring again. The release job's keyring holds only the
new subkey's export, so the published keyring has the primary key and the new
subkey, and neither the old subkey nor its revocation: a host that replaced
its keyring file no longer accepts the old subkey's signatures, and one that
has not still does. Anyone who imported the key into a gpg keyring needs the
revocation itself, `gpg --armor --export "$FPR"` from the offline keyring.
The fingerprint stays the same.

Rotation is a flag day: a host whose keyring lacks the new subkey stops
verifying the repository with the first release signed by it, until it
fetches the new keyring. So put the new keyring (`gpg --export "$FPR"` from
the offline keyring) on hosts through configuration management before that
release.

### Rotating the primary key

If the primary key is lost or compromised, generate a new key as above,
publish the old key's revocation certificate if it was compromised, replace
the fingerprint in the README and in
[`guides/install-and-upgrade.md`](guides/install-and-upgrade.md),
`RELEASE_SIGNING_KEY` and `RELEASE_KEY_FINGERPRINT`, and cut a release. Hosts
must download the new keyring and check its new fingerprint against the
README.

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
   Then edit the `github-pages` environment GitHub creates: its deployment
   policy allows only the default branch, so add the tag rule `v*`, or the
   `pages` job of a release cannot deploy. The deploy job of `pages.yml` is
   gated on the repository not being private, so it switches on by itself;
   run `pages.yml` once by hand to publish the site before the first tag
   (it deploys without `/apt/` until a Release has the archive).
4. **The `release` environment**, with its tag rule, secret and variable, as
   above. The key is generated then.
5. **A tag ruleset.** Under *Settings → Rules → Rulesets*, a tag ruleset
   targeting `v*` that restricts creation, update and deletion to the
   maintainers (bypass list), so no one else can push a release tag and reach
   the `release` environment.
6. **The fingerprint.** Put the primary key's fingerprint into the README
   and [`guides/install-and-upgrade.md`](guides/install-and-upgrade.md), and
   merge that.
7. **The first tag.** Push a signed tag `v0.1.0`. Check the Release, then
   install from the apt repository on a test host following the README.
