# Security

Please report vulnerabilities privately through GitHub: **Security → Report a vulnerability** on this repository.
Don't open a public issue.

Only the latest release is supported; installed copies update themselves to it.

## What the binary does on the network

- Proxies an allowlist of GitHub API calls for the UI, with your `gh` token, from `127.0.0.1` only.
- Checks `https://github.com/mitio/diff-review/releases/latest` for updates and downloads release assets, verified
  against `SHA256SUMS` and, when `gh` is installed, the GitHub build provenance attestation.
  `DIFF_REVIEW_NO_UPDATE=1` turns this off.
