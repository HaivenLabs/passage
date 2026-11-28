# Supply-chain security

Passage treats dependency installation and CI as production security
boundaries. A dependency must not execute an unreviewed lifecycle script,
introduce an exotic source, or silently weaken lockfile trust. The root pnpm
policy therefore requires a 24-hour release age, rejects trust downgrades and
exotic transitive sources, and denies dependency build scripts by default.
The hosted Next application is part of the same pnpm workspace and lockfile.
If a future dependency requires a native build, the exception must be
reviewed, documented here, and added explicitly to the appropriate allowlist.

The lifecycle-script allowlist contains only `esbuild`, the bundler used by
Vitest. Its install step selects the platform binary required to execute tests;
all other dependency build scripts remain denied by default.

`undici-types@6.21.0` is temporarily excluded from the publisher-trust check
because the historical release predates usable provenance metadata. Owner:
Passage maintainers. Scope: that exact version only. Compensating controls:
lockfile integrity, frozen installs, 24-hour release age, and full-graph audit.
Expiry: 2026-12-31. Remove the exception when the type stack advances to a
provenance-verifiable release, or stop the build at expiry.

CI uses frozen lockfile installs, least-privilege permissions, non-persistent
checkout credentials, immutable action references, dependency auditing, and
optional GitHub-native dependency review/CodeQL/SBOM jobs. The latter jobs are
non-blocking when repository security features are unavailable; the install,
audit, test, and build gates remain mandatory.

This policy protects against compromised packages and credential-exfiltration
campaigns, but does not replace organization controls. Repository owners must
also enforce phishing-resistant MFA, protected branches, secret scanning and
push protection, Dependabot alerts, and short-lived OIDC publication
credentials before enabling package publication.
