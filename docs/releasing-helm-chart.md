# Releasing the Helm chart

The chart in [`charts/retyc-paste`](../charts/retyc-paste) is published as an OCI artifact,
`oci://ghcr.io/retyc/charts/retyc-paste`, and listed on
[Artifact Hub](https://artifacthub.io/packages/helm/retyc-paste/retyc-paste).

It is released by pushing a `chart/vX.Y.Z` tag, independently of the Go binary (`vX.Y.Z`
tags) and of the JS packages (`js/vX.Y.Z`). The
[`Release chart`](../.github/workflows/release-chart.yml) workflow packages it, pushes it to
GitHub Container Registry and signs it with cosign (keyless, GitHub OIDC): no token to manage.

Two versions live in [`Chart.yaml`](../charts/retyc-paste/Chart.yaml):

- `version`: the chart itself. Bump it on **every** change to the chart.
- `appVersion`: the retyc-paste release deployed by default (the image tag, without `v`).

## Release a new version

1. From an up-to-date `master`, create a branch and edit `charts/retyc-paste/Chart.yaml`:

   - `version`: the new chart version;
   - after an application release, `appVersion` **and** the image of the
     `artifacthub.io/images` annotation (`make chart-lint` fails when they differ);
   - `artifacthub.io/changes`: replace the list with the changes of this version (kinds:
     `added`, `changed`, `deprecated`, `removed`, `fixed`, `security`). Artifact Hub shows
     it as the changelog. Set `artifacthub.io/containsSecurityUpdates` accordingly.

   ```sh
   git switch -c chore/chart-v0.2.0
   $EDITOR charts/retyc-paste/Chart.yaml
   make chart-lint chart-test
   ```

2. Commit, open a pull request and merge it. CI lints the chart, runs its unit tests and
   installs it in a kind cluster.

   ```sh
   git add charts/retyc-paste/Chart.yaml
   git commit -m ":bookmark: Release the Helm chart 0.2.0"
   ```

3. Tag the merge commit on `master` and push the tag:

   ```sh
   git switch master && git pull
   git tag chart/v0.2.0
   git push origin chart/v0.2.0
   ```

   The workflow then:
   - checks that the tag is on `master` and that the chart version equals the tag;
   - lints and packages the chart, pushes it and signs it;
   - refreshes the Artifact Hub metadata (`artifacthub.io` tag).

4. Check the version: `helm show chart oci://ghcr.io/retyc/charts/retyc-paste --version 0.2.0`.
   Artifact Hub picks it up within about half an hour.

### Pre-releases

A version such as `0.2.0-rc.1` (tag `chart/v0.2.0-rc.1`) is only installed with an explicit
`--version` or with `--devel`. Set `artifacthub.io/prerelease: "true"` for it.

### Choosing the version

Semantic versioning on the values of the chart: a renamed or removed value, or a change
that needs a manual step on upgrade (e.g. a new claim), is breaking. While the major version
is 0, a breaking change bumps the minor version. A new `appVersion` is at least a patch
release, or more when the application release itself calls for it.

## If something goes wrong

- **Version mismatch**: the workflow stops before publishing. Delete the tag
  (`git push --delete origin chart/v0.2.0 && git tag -d chart/v0.2.0`), fix `Chart.yaml`, tag
  again.
- **Failed after the push step**: re-run the workflow. A version already in the registry is
  not pushed again, only signed.
- **A bad version is out**: release a fix under a new version. To hide the bad one, delete
  that version of the `charts/retyc-paste` package in the GitHub organization packages.

## One-time setup

1. **Package visibility.** After the first release, the `charts/retyc-paste` package appears
   under the organization packages. In its settings, set the visibility to *Public* (a new
   package may start private), and check under *Manage Actions access* that the repository
   `retyc/retyc-paste` has the *Write* role.

2. **Artifact Hub.** Sign in on [artifacthub.io](https://artifacthub.io), then *Control
   Panel → Repositories → Add*:

   | Field | Value |
   |---|---|
   | Kind | Helm charts |
   | Name | `retyc-paste` |
   | Display name | Retyc Paste |
   | URL | `oci://ghcr.io/retyc/charts/retyc-paste` |

   The name is part of the package URL and of the badge in the chart README.

3. **Verified publisher.** Copy the repository ID shown in the control panel into
   [`charts/artifacthub-repo.yml`](../charts/artifacthub-repo.yml) (`repositoryID`), and make
   sure `owners` lists the email of the Artifact Hub account. It is pushed with the next
   chart release; the badge appears after the next scan.
