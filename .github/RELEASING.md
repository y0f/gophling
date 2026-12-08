# Releases

Pushing a `v*` tag runs the [release workflow](workflows/release.yml):

1. GoReleaser builds Linux amd64 and arm64 archives of `api` and `migrate`,
   an SBOM for each archive, and a `checksums.txt` signed with cosign keyless
   signing, and uploads them to a draft release.
2. Public GitHub.com repositories get build provenance attestations for every
   archive. Private repositories skip this step, because attestations there
   need GitHub Enterprise Cloud.
3. The workflow publishes the draft.

A failure before step 3 leaves a draft; fix the cause and rerun the workflow,
which reuses the draft. Never move a published tag to repair a release; tag a
new version instead.

Turn on [immutable releases](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes)
in the repository settings to lock published tags and assets.

## Try it locally

```sh
goreleaser check
goreleaser release --snapshot --clean --skip=publish,sign
```

Use the GoReleaser and Syft versions pinned in the workflow.

## Verify a release

Replace `TAG` with the release tag, `ARCHIVE` with the downloaded file name,
and `OWNER/REPOSITORY` with the repository that published it.

```sh
cosign verify-blob --bundle checksums.txt.bundle \
  --certificate-identity 'https://github.com/OWNER/REPOSITORY/.github/workflows/release.yml@refs/tags/TAG' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

For public repositories, also verify the build provenance:

```sh
gh attestation verify ARCHIVE --repo OWNER/REPOSITORY \
  --signer-workflow OWNER/REPOSITORY/.github/workflows/release.yml \
  --source-ref refs/tags/TAG
```

When the release is marked **Immutable**, also check GitHub's release
attestation:

```sh
gh release verify TAG --repo OWNER/REPOSITORY
gh release verify-asset TAG ARCHIVE --repo OWNER/REPOSITORY
```
