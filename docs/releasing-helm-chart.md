# Releasing the Helm chart

The chart in [`charts/retyc-paste`](../charts/retyc-paste) is published in two places:

- a Helm repository on GitHub Pages, [retyc.github.io/retyc-paste](https://retyc.github.io/retyc-paste)
  (`helm repo add retyc-paste https://retyc.github.io/retyc-paste`);
- an OCI artifact, `oci://ghcr.io/retyc/charts/retyc-paste`, signed with cosign and listed on
  [Artifact Hub](https://artifacthub.io/packages/helm/retyc-paste/retyc-paste).

There is no tag to push: the [`Release chart`](../.github/workflows/release-chart.yml)
workflow runs on every push to `master` that touches `charts/`, and releases the chart when
the `version` of its `Chart.yaml` has no release yet. It is versioned independently of the Go
binary (`vX.Y.Z` tags) and of the JS packages (`js/vX.Y.Z`).

Two versions live in [`Chart.yaml`](../charts/retyc-paste/Chart.yaml):

- `version`: the chart itself. Bump it on **every** change to the chart, otherwise the
  change is merged but never published.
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
   git switch -c chore/chart-0.2.0
   $EDITOR charts/retyc-paste/Chart.yaml
   make chart-lint chart-test
   ```

2. Commit, open a pull request and merge it. CI lints the chart, runs its unit tests and
   installs it in a kind cluster.

   ```sh
   git add charts/retyc-paste/Chart.yaml
   git commit -m ":bookmark: Release the Helm chart 0.2.0"
   ```

3. On the merge, the workflow:
   - lints and packages the chart;
   - creates the GitHub release `retyc-paste-0.2.0` (tag of the same name) holding the
     package, not marked as latest, and updates `index.yaml` on the `gh-pages` branch;
   - pushes the package to the OCI registry and signs it;
   - refreshes the Artifact Hub metadata (`artifacthub.io` tag).

4. Check the version: `helm repo update && helm search repo retyc-paste`, and
   `helm show chart oci://ghcr.io/retyc/charts/retyc-paste --version 0.2.0`. GitHub Pages
   takes a minute to publish, Artifact Hub picks the version up within about half an hour.

### Pre-releases

A version such as `0.2.0-rc.1` is only installed with an explicit `--version` or with
`--devel`. Set `artifacthub.io/prerelease: "true"` for it.

### Choosing the version

Semantic versioning on the values of the chart: a renamed or removed value, or a change
that needs a manual step on upgrade (e.g. a new claim), is breaking. While the major version
is 0, a breaking change bumps the minor version. A new `appVersion` is at least a patch
release, or more when the application release itself calls for it.

## The landing page

[retyc.github.io/retyc-paste](https://retyc.github.io/retyc-paste) is the `index.html` of the
`gh-pages` branch, written by hand; the workflow only touches `index.yaml` next to it. To
change the page:

```sh
git switch gh-pages && git pull
$EDITOR index.html
git commit -am ":memo: Landing page: ..." && git push
git switch -
```

## If something goes wrong

- **Nothing was released**: the `version` of `Chart.yaml` already has a release. Bump it.
- **Failed after the GitHub release**: re-run the workflow from the Actions tab
  (`workflow_dispatch`). A version already released or already in the registry is not
  published again, and the Artifact Hub metadata is pushed on every run.
- **A bad version is out**: release a fix under a new version. To withdraw the bad one,
  delete its GitHub release and tag, its entry in `index.yaml` on `gh-pages`, and that
  version of the `charts/retyc-paste` package in the organization packages.

## One-time setup

1. **`gh-pages` branch.** It must exist before the first release, with the landing page:
   chart-releaser only adds `index.yaml` to it. Then *Settings → Pages → Deploy from a
   branch*, `gh-pages`, `/ (root)`.

2. **Package visibility.** After the first release, the `charts/retyc-paste` package appears
   under the organization packages. In its settings, set the visibility to *Public* (a new
   package may start private), and check under *Manage Actions access* that the repository
   `retyc/retyc-paste` has the *Write* role.

3. **Artifact Hub.** Sign in on [artifacthub.io](https://artifacthub.io), then *Control
   Panel → Repositories → Add*:

   | Field | Value |
   |---|---|
   | Kind | Helm charts |
   | Name | `retyc-paste` |
   | Display name | Retyc Paste |
   | URL | `oci://ghcr.io/retyc/charts/retyc-paste` |

   The name is part of the package URL and of the badge in the chart README. Only the OCI
   repository is registered, so the chart is listed once.

4. **Verified publisher.** Copy the repository ID shown in the control panel into
   [`charts/retyc-paste/artifacthub-repo.yml`](../charts/retyc-paste/artifacthub-repo.yml)
   (`repositoryID`), and make sure `owners` lists the email of the Artifact Hub account. It
   is pushed on the next run of the workflow; the badge appears after the next scan.
