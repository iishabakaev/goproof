# Security policy

## Report a security issue

If a bug could expose data, run unexpected commands or make GoProof
certify unsafe code, keep the reproducer private. Avoid public issues,
pull requests and CI logs containing exploit details.

Use **Report a vulnerability** on the
[GitHub security page](https://github.com/iishabakaev/goproof/security)
when the button is available. If it is absent, open an
[issue](https://github.com/iishabakaev/goproof/issues/new) asking the
maintainer for a private contact. Leave the technical details out until
you have that channel.

In the private report, include the affected commit or version, target
build, Go and Z3 versions, reproduction steps and impact. For a false
proof, include the exact contract, a valid input and the actual Go result.
Replace proprietary code with a minimal example where possible.

## Run checks safely

- Verify [bundled binaries and Go module archives](CONTRIBUTING.md#build-bundles-with-z3)
  against a trusted checksum before use. The CLI, Go API and plugin
  extract bundled Z3 to a private temporary directory and run it by
  absolute path. Overlapping checks share the executable until the
  last one finishes. Use a trusted temporary directory that allows
  execution. Forced termination can leave files behind. Update the
  bundle and rebuild applications to update Z3. Regular module
  builds use the external `z3` on `PATH`.
- Check trusted workspaces or isolate untrusted submissions. GoProof
  inspects function bodies without executing them, but invokes Go build
  tools and Z3. Build settings and external tools are part of the trust
  boundary. Use trusted executables and restrict credentials and write
  access in CI.
- Reports can contain source expressions, file paths, module names,
  build flags and solver output. Review them before sharing.
- A proof applies to the selected build and declared preconditions.
  Review [coverage changes](docs/guide/cli.md#compare-proof-scope)
  before relying on a successful run. Preserve trusted baselines separately
  from changes being checked.

During development, fixes target `main`. There are no separate maintenance
branches. Include the revision you tested so maintainers can reproduce it.
