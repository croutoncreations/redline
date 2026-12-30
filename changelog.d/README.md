# Changelog fragments (`changelog.d/`)

To avoid `CHANGELOG.md` merge conflicts across concurrent PRs, add a small
fragment file in this directory for user-visible changes instead of editing
`CHANGELOG.md` directly.

## Naming

```text
changelog.d/<short-slug>.<category>.md
```

Valid categories:

- `added` -> `### Added`
- `changed` -> `### Changed`
- `fixed` -> `### Fixed`
- `removed` -> `### Removed`

## Format

One concise Markdown bullet (starting with `- `):

```markdown
- Redact account email addresses from OpenUsage card errors.
```

## Release assembly

When preparing a release, run:

```bash
scripts/assemble-changelog.sh --version X.Y.Z --apply
```

This folds all fragments (and any existing `## [Unreleased]` entries) into
`CHANGELOG.md` under `## [X.Y.Z] - YYYY-MM-DD` and deletes the consumed
fragment files.
