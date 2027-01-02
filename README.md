# ExposureMap

**See what a Docker Compose change opens up before you merge it.**

Compose diffs are easy to misread. Changing `127.0.0.1:5432:5432` to `5432:5432` looks like a tidy-up, but it binds your database to every interface of the host. Adding a service to a second network or mounting the Docker socket can look just as harmless.

ExposureMap compares the old and new versions and explains the effect: which services are now exposed, what each one can reach, and how far a compromise could spread. It also follows Traefik labels and mounted Caddyfiles, so it sees routes through your proxy and not only published ports.

For the port change above, it reports:

```text
EM-COMPOSE-002: Host binding widened from loopback
Service:  db
Evidence: 127.0.0.1:5432->5432/tcp -> *:5432->5432/tcp
Impact:   The port is bound on all host interfaces. Other machines may be able to connect, [...]
          If `db` is compromised, it can connect to 1 service on a shared network: `app`.
```

Why use it:

- **It reviews the change, not the whole setup.** You see what a pull request made worse, not a list of everything that could be better.
- **It is easy to try.** Add the [GitHub Action](#github-action), or [install](#install) a single binary. There is no account or server.
- **It is safe to run.** It only reads files. It never starts containers or runs your code, and it sends no telemetry.
- **It is honest about gaps.** The same input always gives the same report, and no AI is involved. What it cannot work out is reported as incomplete, never as a pass.

It does not check your live firewall or DNS, scan images for vulnerabilities, or read Kubernetes files. It is a `v0.x` prerelease, so it warns and never blocks a merge.

## The review question

ExposureMap is designed to answer:

> Does this change expose anything new or weaken an existing boundary?

It models observed bindings as:

- `host-exposed`: published on a host interface.
- `internal`: reachable only through observed container networks.
- `unknown`: static configuration is insufficient for a verdict.

ExposureMap will not call a service Internet-accessible unless explicit project context identifies a public interface, host, or network.

## Current analyzer slice

The current CLI accepts one primary Compose file plus explicit ordered overrides for each revision. It supports bounded local includes and service inheritance, then normalizes services, resolved image references, published ports, Compose networks, bind mounts, privileged mode, added capabilities, and host network mode with the reference `compose-go` loader. Exact plain `${NAME}` expressions in the published-port position are preserved as symbolic bindings.

It lists these informational changes:

- `host-port-added`, `host-port-changed`, and `host-port-removed`: a service started or stopped publishing an exact host binding, or moved it to another host address, host port, or container port. When more than one old and new binding could belong together, they are listed as added and removed.
- `host-network-added` and `host-network-removed`: a service joined or left the host network.
- `shared-network-changed`: a service started or stopped using the network of another service with `network_mode: service:<name>`, as in a VPN sidecar setup.
- `proxy-route-added`, `proxy-route-changed`, and `proxy-route-removed`: a route that a service declares in its Traefik labels, with its rule, entrypoints, and middlewares, or that a mounted Caddyfile sends to the service, with its matchers and guards. A route that loses a middleware is a change, and so is one router replaced by another on the same service.
- `proxy-entrypoint-added`, `proxy-entrypoint-changed`, and `proxy-entrypoint-removed`: a listener that a Traefik service configures with command flags, with its port, TLS, and redirect.
- `peer-path-added` and `peer-path-removed`: a host-exposed service gained or lost a shared network with a distinct peer.
- `peer-path-exposed` and `peer-path-unexposed`: the shared network stayed, but the source became host-exposed or stopped being host-exposed.
- `internal-path-added` and `internal-path-removed`: two services that are both not host-exposed gained or lost a shared network. Each pair is listed once.

Traefik routes come only from container and `deploy` labels, and entrypoints only from the command of a service that uses the `traefik` image, for Traefik version 1 to 3. A listed route does not mean that a proxy serves it. Each route change has a `note` that says what it means for the service. For an added or changed route it also summarizes the services that share a network with the service, when there are any, and names at most five of them. Routes from Traefik configuration files, containers exposed without labels, middleware definitions, and version 1 authentication labels are not read. Variables without a value stay as written.

Caddy routes come from the Caddyfile that the project mounts from the repository into a Caddy service, as a bind mount or a Compose config. `reverse_proxy` and `php_fastcgi` count when the upstream is the service name, `container_name`, `hostname`, or a network alias of a service in the project. Guards are the directives that can reject a request before it is proxied: `basic_auth`, `forward_auth`, `abort`, `error`, and `respond` with a 4xx status. They are listed as written, and not checked for strength. Directives from plugins are not recognized. A Caddyfile that is missing, or that imports other files, changes the order of these directives, or uses a variable as an upstream, adds no routes. The report then says in its diagnostics that the routes were not compared.

A service that uses `network_mode: service:<name>` gets the networks and host exposure of that service. The Compose file does not show which of them listens on a published port, so findings about the joined service say so and have medium confidence unless the network is the host's.

Changes have no severity, confidence, or remediation. They never affect the exit code or warning scorer. Ports that Docker does not publish are ignored: those of a service with `network_mode: none` or `host`, or with only `internal: true` networks.

The five deterministic warning rules are:

- `EM-COMPOSE-001`: new host port.
- `EM-COMPOSE-002`: loopback binding widened to a wildcard address.
- `EM-COMPOSE-003`: host network mode introduced.
- `EM-COMPOSE-004`: a host-exposed service becomes privileged, gains a sensitive bind mount, or gets `SYS_ADMIN`, `SYS_MODULE`, or `DAC_READ_SEARCH` through `cap_add`.
- `EM-COMPOSE-005`: a host-exposed service gains a new shared-network path to an internal service whose exact image basename is on the conservative data-service allowlist.

Each finding has an `impact` list that says what the change means, such as who can connect, which services the changed service can reach, and whether a compromise extends to the host. These statements come only from the head revision, so they do not account for firewalls, authentication, or anything else outside the files.

Rule 005 has high severity, or medium when the exposed service can only be reached from the host itself or the data service is new in head. It is a medium-confidence warning based only on exact image basenames. It does not claim Internet accessibility, exploitability, missing authentication, or a vulnerability in the target image.

Run a comparison as JSON:

```sh
go run ./cmd/exposuremap diff \
  --base path/to/base/compose.yaml \
  --head path/to/head/compose.yaml \
  --format json
```

`--format` also accepts `markdown`, `mermaid`, and `sarif`:

- `mermaid` draws the informational changes. Solid edges are exposure that head adds, dotted edges are exposure that it removes, and a drawn service with a finding has a thick border.
- `sarif` is for code-scanning upload. Run it from the repository root, because locations are relative to the working directory. Every result has level `warning` and no security severity, so an upload does not fail a check by default. Incomplete analysis gives an `EM-INCOMPLETE` result instead of an empty list. Services declared only in an included or extended file are placed on the first line of the head file.

Repeat `--base-override` or `--head-override` in Compose merge order. Each revision defaults its import root to the primary file's directory. Use an explicit root when approved local imports live in a parent directory:

```sh
go run ./cmd/exposuremap diff \
  --base revisions/base/compose.yaml \
  --base-root revisions/base \
  --base-override revisions/base/compose.prod.yaml \
  --head revisions/head/compose.yaml \
  --head-root revisions/head \
  --head-override revisions/head/compose.prod.yaml \
  --format json
```

Overrides are never discovered automatically. Supported imports are short or long local `include` declarations, ordered include path lists, relative `project_directory`, and recursive same-file or local-file `extends`.

When a graph-relevant Compose variable has a known nonsecret value, pass one explicit context file:

```yaml
# .exposuremap.yml
schema_version: 1
variables:
  common:
    DATA_ROOT: ./data
  base:
    WEB_PORT: "8080"
  head:
    WEB_PORT: "8081"
```

```sh
go run ./cmd/exposuremap diff \
  --base path/to/base/compose.yaml \
  --head path/to/head/compose.yaml \
  --context .exposuremap.yml \
  --format json
```

A required variable without a value, such as `${JWT_SECRET:?set it}`, makes the report incomplete. It needs no context value in the `environment`, `command`, `entrypoint`, `healthcheck`, `labels`, and `x-` fields of a service, or in a top-level `x-` section. The exception is a Traefik `command` written as one string.

`common` values apply to both revisions; `base` and `head` override them independently. Variable names use Compose identifier syntax and values must be YAML strings. ExposureMap never searches for this file automatically, and invalid context input is rejected without printing its path or values.

Use `--format markdown` for a review-oriented report. Complete analyses are deliberately reported as `warn`, even with no findings. Unsupported or unresolved inputs are `incomplete`. Both exit `0`; this prototype cannot become an accidental CI gate. Invalid invocations and output failures exit `2`.

Each revision may read at most 64 Compose files, 1 MiB per file, 8 MiB total, and 16 recursive import edges. Imports must be static relative regular files beneath the selected root. Absolute paths, remote references, root escapes, interpolated import paths, symlinks, non-regular files, and include `env_file` are incomplete. The isolated import view does not expose ambient `.env` files.

For services with a local build, the adapter reads the referenced Dockerfile only to resolve, on a best-effort basis, the base image of the stage named by `build.target`, or of the last stage when no target is set. Any other Dockerfile analysis, label files, other proxy configuration files, policy, nginx, Kubernetes, Terraform, live Docker state, firewalls, DNS, Nginx Proxy Manager, and Apache remain outside the current analyzer slice. The adapter analyzes the default Compose projection with no profiles enabled, so profile-gated services are excluded. Compose files with top-level `jobs` or service `pre_start` hooks are reported as incomplete, because those containers are not modeled. The same applies to a service that joins the network of a container outside the project, such as `network_mode: container:vpn`. Files with more than one YAML document are also incomplete. It does not infer profile settings or read process variables; interpolation uses only inline defaults and values from an explicitly selected context file. Service-level `env_file` declarations are accepted as container-environment metadata, but the referenced files are never read and their values do not affect the graph.

## Install

With Homebrew, on macOS or Linux:

```sh
brew install iuliandita/tap/exposuremap
```

On Arch Linux, install [`exposuremap-bin`](https://aur.archlinux.org/packages/exposuremap-bin) from the AUR.

Download an archive for Linux, macOS, or Windows from the [releases](https://github.com/iuliandita/exposuremap/releases) and check it against `SHA256SUMS`, or build from source:

```sh
go install github.com/iuliandita/exposuremap/cmd/exposuremap@v0.2.1
```

Or run the container image. It is on `ghcr.io/iuliandita/exposuremap` and `docker.io/iuliandita/exposuremap`, for amd64 and arm64:

```sh
docker run --rm --network none --volume "$PWD:/work:ro" \
  ghcr.io/iuliandita/exposuremap:v0.2.1 \
  diff --base base/compose.yaml --head compose.yaml --format markdown
```

It runs as a non-root user. With `--read-only`, also pass `--tmpfs /tmp`, because the analyzer works on a temporary copy of the files.

`v0.x` versions are prereleases. Rules, change kinds, and the report schema can still change between them.

## GitHub Action

The action compares the Compose project in a pull request with its base and writes the report to the step summary. Findings never fail the job. It builds the analyzer from source and does not run Docker or anything else from your repository.

```yaml
on: pull_request

permissions:
  contents: read

jobs:
  exposure:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 2
          persist-credentials: false
      - uses: iuliandita/exposuremap@v0.2.1
        with:
          compose-file: compose.yaml
```

Pin the full commit SHA of a release if a moved tag is a concern for you. `fetch-depth: 2` gives the action the base revision. On a pull request the default `base-ref`, `HEAD^1`, is the base branch. On a push it covers only the last commit. The other inputs are `override-files`, one path per line, and `context-file`. The context file is read from the pull request itself.

The outputs are `complete`, `markdown-file`, and `sarif-file`. `complete` is `false` when a revision could not be fully analyzed, so do not treat an empty report as safe without checking it. To upload `sarif-file` to code scanning, add `security-events: write` and the `github/codeql-action/upload-sarif` action, with the condition `steps.<id>.outputs.sarif-file != ''`. There is no SARIF file when the Compose file was removed.

## What exists now

- A versioned, metadata-only benchmark corpus format.
- Twelve researched public-repository seeds with license metadata.
- Path-first GitHub history mining that avoids enumerating every pull request.
- Repository-level training, validation, and evaluation splits.
- Independent primary/secondary review with required human adjudication.
- Exact technical gates for completeness, resolution, precision, usefulness, and false CI failures.
- Immutable case materialization with upstream blob SHAs, local SHA-256 checksums, and bounded private cache files.
- A deterministic graph, informational host-port, proxy-route, and peer-path changes, five Compose warning rules, and stable JSON, Markdown, SARIF, and Mermaid reports.
- A warning-only GitHub Action.
- Atomic benchmark run bundles with scorer-compatible results and per-case review reports.
- Deterministic training-derived mutations for each implemented rule.

Run the current tests:

```sh
go test -race ./...
```

Inspect the CLI:

```sh
go run ./cmd/exposuremap help
```

See [benchmark/README.md](benchmark/README.md) for the corpus and reviewer workflow.

## Safety boundary

The analyzer will never execute repository code, builds, hooks, containers, Docker, or proxy binaries. Analysis does not require network access, telemetry, or an LLM, and identical approved inputs remain deterministic.

A report with no findings means only "no warning-level boundary widening was detected within observed inputs." Informational changes may still be present, and the report is not proof that a deployment is secure. Runtime state, firewall rules, DNS, application authentication, vulnerabilities, and generated configuration may remain unobserved.

## License

Apache-2.0.
