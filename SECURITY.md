# Security

## Supported versions

Only the latest release is supported.

## Report a problem

Use GitHub private vulnerability reporting:
<https://github.com/phuoctmse/Momus/security/advisories/new>

Never report a security problem in a public issue.

## What counts

- A secret gets past the masker.
- A host folder or an existing volume is mounted.
- A container has network access while it should be off.
- momus removes resources it did not create.

Access to Docker is equivalent to root on the machine. See
[Safety](README.md#safety).
