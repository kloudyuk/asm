# Working on asm

Read DECISIONS.md and README.md before changes. Use Cobra for commands and
pflag for flags and huh for the searchable single-selection UI. Keep one
authentication service for login/configure/list --check and AWS/EKS/SSM access
modes.
Read Unified profile shells and shared regions in DECISIONS.md before shell or
region changes; read SSM instance sessions before SSM changes. Keep kubeconfig
and child environment isolated and clean up temporary files when the shell exits.
Do not print credentials, SSO tokens, process environments or raw AWS configuration
contents. Never log
browser protocol traffic, authentication URLs or SAML payloads.

Tests must use fake AWS/browser responses and temporary config/cache paths.
From the repository root, run go -C src test ./..., go -C src test -race ./...,
go -C src vet ./... and git diff --check.
Do not authenticate or modify real browser state or AWS configuration as part of
tests. Preserve unrelated config content and user work. Make a reviewed local
implementation commit; never push without explicit instruction.

Package ownership and dependency rules are recorded under Internal package
boundaries in DECISIONS.md. The Go module lives in src/. Keep src/main.go as the
executable entry point; command composition belongs in src/internal/cli. Put tests
beside their owning code and use src/internal/testutil only for synthetic test
fixtures, never production code.
