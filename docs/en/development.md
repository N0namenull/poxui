# Documentation development

## Build locally

Use Python 3.12+ and Node 22.12+:

```sh
make docs-preview
```

This creates `.venv-docs`, builds the documentation in strict mode in `site/`, and serves it on port 8097. Set `DOCS_PORT` to use another port. `make docs` builds without serving. The equivalent manual steps are:

```sh
python3 -m venv .venv-docs
.venv-docs/bin/pip install -r requirements-docs.txt
DOCS_SITE_URL=http://localhost:8097/ .venv-docs/bin/mkdocs build --strict
python3 -m http.server 8097 --directory site
```

Open `http://localhost:8097/` for English and `/ru/` for Russian. The server serves static files only. `npm run build:micro` builds the production router UI in `web/dist-micro`.

## Go race detector

Run `make test-race` to repeat the Go tests of `make test` with `-race`. The race detector requires cgo, so the target sets `CGO_ENABLED=1` and needs a C compiler on Linux. Race-instrumented tests run several times slower. The **Go race detector** CI job runs the same target on every pull request. In a release run it skips only a draft revision that is an ancestor of, or equal to, the last `main` commit before the target existed; a missing target on any later revision fails the job. It finds only races that the tests actually execute and does not cover router builds, which use `CGO_ENABLED=0`.

## Go test coverage

Run `CGO_ENABLED=0 make coverage` to generate `coverage.out` with the same Go version, production tags, and Go packages as `make test`. Run `go tool cover -func=coverage.out` to inspect statement coverage locally. The report does not include the frontend, installer, or network integration tests.

The separate **Go coverage** workflow runs `make coverage` on pushes to `main` and on manual runs on `main`. Coverage has no merge threshold and is not a release gate.

## Embedded engine modules

Run `go mod download` after cloning; no Git submodules are required. Root `go.mod` keeps upstream import paths and pins the embedded engine and its dependency forks through versioned `replace` directives. Go does not inherit replacement directives from dependencies; keep the pins in the root module and review them together when updating the engine. Unused protocol dependencies are removed rather than retained for unsupported build variants.

Makefile and CI select Go **1.27.5** from the root `go.mod` `go` directive. For direct commands, use `GOTOOLCHAIN=go1.27.5 go …` when your PATH selects a different compiler. Do not copy the entire upstream `LX_TAGS`: PoxUI owns a smaller VLESS-only feature set and does not enable the tags requiring `-checklinkname=0`.

Release source archives contain the module manifests and build scripts. Rebuilding fetches the exact versions verified by `go.sum`; it does not require Git submodule initialization. Do not replace pins with `@latest`.

## Security scanning

`make vulncheck` runs `tools/vulncheck.sh`. It builds a pinned govulncheck and scans `./cmd/poxui` for linux/amd64 with cgo disabled, the `go.mod` toolchain, and the production Makefile tags, so standard-library advisories match the compiler and build configuration of the router binaries. Other architectures share the module set, but architecture-specific code is analyzed only for amd64; test tooling is outside the scan. It then runs `npm audit --omit=dev` for the frontend packages embedded in the panel. Govulncheck fails only on vulnerabilities reachable from PoxUI code; module-only findings are informational. The scan needs network access to the Go vulnerability database and the npm registry.

The **Security scans** workflow runs the same check on pull requests, on pushes to `main`, and daily. Scheduled and manual runs also rescan the source of the latest published release with that release's toolchain, lockfiles, and tags, so advisories disclosed after a release surface without a new commit. A new advisory can fail an unrelated pull request: update the dependency or the `go` directive instead of skipping the scan. A failed release rescan calls for a patch release.

The **CodeQL** workflow analyzes Go (compiled with the production protocol tags), TypeScript/Vue, and the workflow files on pull requests, on pushes to `main`, and weekly. Findings appear in the repository's code scanning alerts. Uploading results requires Advanced Security; where it is unavailable the workflow is skipped unless the repository variable `CODEQL_ENABLED=true` is set (for example under an organization license), and a summary explicitly reports that no CodeQL analysis ran. Repository rules decide whether either check is required for merging.

### Software bill of materials

New releases publish `poxui.spdx.json`, an SPDX 2.3 JSON SBOM listed in `SHA256SUMS`. When the release run attests its payload, the SBOM is covered by the [release provenance](getting-started.md#verify-release-provenance) attestation like every other listed file; a draft resumed from a later `main` commit publishes without new attestations. `tools/generate-sbom.sh` runs a pinned Syft over every router binary and the production part of `web/package-lock.json`. Go modules, replacements, and the standard library version come from each binary's embedded build information, so the SBOM reflects the actual build tags and toolchain.

The document uses the commit time as its creation time and a namespace derived from the version, the commit, and a digest of the normalized document, so different inventories never share a namespace. Rebuilding the same payload yields identical bytes, so a release repair can verify an already published SBOM. Releases built before the generator existed have no SBOM, and their repairs keep the original layout. To produce one locally after `make build-router`, run `make sbom`; it writes `dist/poxui.spdx.json` and uses `RELEASE_VERSION` when set.

## Memory gate { #memory-regression-gate }

`make build` and `make build-router` require both memory gates, including under parallel make. The original 128 MiB gate measures VLESS without Geneva. The 256 MiB gate exercises Geneva and counts the daemon and its children together. Neither gate allows swap. Use Linux with two CPUs, cgroup v2, privileged Docker, NFQUEUE, Python 3.12+ and the toolchain from `go.mod`. The builder verifies the pinned geneva_c archive before embedding it; the router needs no download. Run the gates separately with:

```sh
make memory
make memory-geneva
```

The CI-only target compiles router artifacts without certifying either gate:

```sh
make build-router-ci
```

That target does not certify memory. Do not use it instead of the public local targets when a binary must have passed the gate.

The gate builds the production daemon with the embedded panel and measures it inside a 128 MiB router container without swap and with 2 CPUs, using the production runtime defaults from `cmd/poxui/runtime.go` (a 48 MiB Go soft memory limit, a 20% GC trigger, and `GOMAXPROCS` capped at 2). The daemon runs a single VLESS connection over TCP with 8 verified TCP streams plus UDP echo traffic, requires at least 10 Mbps aggregate verified echo, performs 10 Apply operations, and then drains. Every RSS sample and the lifetime `VmHWM` must stay at or below 64 MiB; the router container must not be OOMKilled; and a disable/re-enable sequence must prove no direct leak while the connection is disabled. Missing samples, failed transfers, incomplete drain, stalled streams, threshold breaches, or cleanup errors fail the gate. There is no retry and no forced GC.

The router container owns the memory limit; the fixture's peer, echo server, traffic generator, and sampler stay outside its memory cgroup. Reports, raw samples, transfer evidence, logs, the binary size, and build identities are retained under `.agents-work/` and uploaded as CI evidence even when the job fails. Review the report before changing a threshold; do not raise a budget merely to make a gate green. A threshold change requires a separate rationale and before/after measurements.

The fixture runs at the Docker server's native Linux architecture. Results are not an ARM64/MIPS hardware certification, a long-duration leak audit, or a DNS-leak/security guarantee. The gate measures the production daemon with the embedded UI assets; router cross-builds compile the same UI-enabled binaries. Public local build entry points do not bypass the gate when Docker is unavailable. The CI-only router target compiles without the gate and is not a local substitute for it.

### Runtime and conflicting host measurements

Local build gating is deliberate: the public targets `make build` and `make build-router` stay fail-closed, including under parallel make. CI does not couple the gate to router compilation; the independent jobs are described above. Tagged release assets still run the gate before the public router targets. Compilation, downloads, image builds, startup, drain waits, evidence handoff, frontend compilation, and router cross-builds add time; cold runs take longer.

If a local gate run fails while the CI **Micro 128 MiB** job passes:

1. Stop the build and retain that run's report, raw phase samples, logs, and manifest. The CI pass does not erase or override the local failure.
2. Compare source/binary identities, Go toolchains, build tags, Docker architectures and resource limits. Record host CPU/memory pressure and other workloads; different architectures or environments are separate observations, not interchangeable repetitions.
3. Investigate the failed phase and distinguish a reproducible increase from an identified environmental cause. If such a cause is corrected, record a separate measurement and retain the original failure and explanation. Do not retry merely until a run passes, force GC, or change thresholds to hide the result.
4. If the discrepancy remains unexplained, keep the local build blocked and review the evidence. Do not bypass the local gate with `-o`, `build-router-ci`, direct build commands, or a previously successful CI result. A passing **Router builds** check does not certify memory.

The memory gate measures the current revision only. Historical comparison artifacts remain historical evidence; the gate does not rerun them.


### Experimental GeoSite and GeoIP { #experimental-geosite-and-geoip }

The live daemon checks the GitHub releases of [V2Fly](https://github.com/v2fly/domain-list-community/releases/latest) (`dlc.dat`) and [ip-location-db](https://github.com/sapics/ip-location-db/releases/tag/latest) (`user-country-ipv4.mmdb`) at startup and every 24 hours. Updates require direct HTTPS access to GitHub and its release storage, not a configured VLESS tunnel. The daemon checks the published SHA-256, reuses unchanged content and retries failures independently after 10 minutes, doubling up to 6 hours. Demo and dry-run do not download data.

An unused list does not change the configuration. Applying a selection pins its digest. Under `micro_geo`, `site_mode` and `ip_mode` accept `auto` or `off`. With no mode, a supplied digest means manual import, otherwise updates are automatic. A new revision must still satisfy the selections and limits or the old rules stay active. Automatic downloads are pruned separately from imports, retaining active and rollback revisions. If a pinned file is missing at startup, interception waits for recovery.

The candidate limits are 8 MiB per snapshot, eight category selections and eight country selections per configuration, 4,096 expanded domain rules and 4,096 IP prefixes, and 256 KiB of expanded domain keys. GeoSite supports exact and suffix matching; a category with keyword or regex rules is rejected, not partially applied. Snapshots are private files in `<config>.geo/`, with up to eight revisions per source. Back up the referenced files with the configuration and retain both active and rollback digests when removing unused files.

These limits are experimental. Run **Geo memory comparison** in GitHub Actions, or run `make web` followed by `sh test/memory/run.sh --geo-matrix` on Linux with privileged Docker and cgroup v2. The comparison builds the unchanged `c9a35a3` control and the candidate on the same runner. It uses three fresh processes per case: control, candidate with Geo off, and small and maximum selections for GeoSite only, GeoIP only, and both. It records routing probes, traffic, refresh/unload samples and router cgroup peak without changing the 64 MiB daemon limit. Results for the pinned synthetic catalogs are not evidence about every external catalog, a release, or a physical router.

## Native package feeds

**Native packages** uses Linux x86-64, Docker, Python 3.12+, OpenSSL, CMake and the pinned tools from `bash tools/packages/toolchain.sh /path/to/bin`. Put that directory on `PATH`, run `make test-packages`, then `bash test/packages/run.sh` with an authenticated GitHub CLI. The latter uses checksum-pinned historical release fixtures and disposable keys, never production keys. It exercises package transactions under a separate 128 MiB container limit. These measurements do not replace the daemon memory gate or certify router firmware.

A manual run on `main` with `release_tag` empty checks the production key pairs and read access with the feed deploy key, without publishing. After binary publication, **Release** dispatches a separate run with the tag. The signing job independently verifies the latest stable release and its provenance. If it fails, leave the last feed intact, resolve the cause and dispatch **Native packages** on `main` with that exact tag. Do not reissue the release or skip attestation checks.

The [feed repository](https://github.com/N0namenull/poxui-packages) serves the current snapshot and, from the second publication, `previous/`. Each snapshot includes source and notices. This is separate from the documentation site below.

## Edit and translate

Maintain matching Markdown filenames under `docs/en/` and `docs/ru/`. Navigation is configured in `mkdocs.yml`; the i18n plugin creates language switching and localized search/navigation.

The local `make ui-demo` command serves the real Micro panel and HTTP API with an in-memory configuration from `examples/micro-demo.yaml`. It never configures host routing or a firewall.

On Linux, the panel uses [`TCP_USER_TIMEOUT`](https://man7.org/linux/man-pages/man7/tcp.7.html) (30 seconds) for HTTP and HTTPS connections, including HTTP/2. The timeout applies to data the peer does not acknowledge. If the socket option cannot be set, PoxUI logs a warning and uses the system TCP timeout. Non-Linux builds use the system timeout.
The Linux panel uses regular TCP, not Multipath TCP, and sets the option on each accepted connection before serving HTTP or negotiating TLS.

## GitHub Pages

The **Documentation** workflow builds and checks both outputs on relevant PRs and pushes to `main`. It uploads only `site/`, containing generated documentation and the demo. Internal reports, local memories, application source maps, credentials, and Go runtime state are not part of that directory.

Enable GitHub Pages with **GitHub Actions** as its source. Documentation builds run automatically on relevant pushes to `main` and on pull requests, but they do not publish. Publishing to Pages is manual: run the **Documentation** workflow on `main` with **Deploy to GitHub Pages** enabled (`deploy=true`); this deploys the built `site/` only. Pull request runs build a preview artifact and never deploy. The default site URL is `https://n0namenull.github.io/poxui/`. A private repository requires a supporting GitHub plan; publishing Pages can make the generated site publicly accessible. Do not change repository visibility merely to enable Pages.

The release workflow and Pages deployment are independent. Follow [CONTRIBUTING](https://github.com/n0namenull/poxui/blob/main/CONTRIBUTING.md) for versioning and [RELEASING](https://github.com/n0namenull/poxui/blob/main/RELEASING.md) for binary releases.
