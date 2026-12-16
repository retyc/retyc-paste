# Contributing

Thanks for helping out. Please open an issue before large changes.

## Setup

Go 1.27+, [bun](https://bun.sh) (the frontend never uses Node/npm) and golangci-lint 2.x.
Run `make help` for the available targets. Before pushing: `make lint test`.

## Commits

- One logical change per commit.
- Message in English, imperative mood, prefixed with a [gitmoji](https://gitmoji.dev) shortcode:
  `:sparkles: Add burn-after-reading to the CLI`.
- The release changelog is grouped by gitmoji, so pick the right one:

| Gitmoji | Use |
|---|---|
| `:sparkles:` | New feature |
| `:bug:` / `:ambulance:` | Bug fix / critical fix |
| `:lock:` | Security fix |
| `:zap:` | Performance |
| `:recycle:` / `:art:` | Refactor / structure |
| `:memo:` | Documentation |
| `:white_check_mark:` | Tests |
| `:globe_with_meridians:` | Translations |
| `:construction_worker:` / `:package:` / `:arrow_up:` | CI / build / dependencies |

## Translations

Translations are welcome: the web interface is translated through `web/src/i18n/<lang>.json` (the
English `en.json` is the source of truth) and, for the long About and Docs pages, whole-page
files `web/src/pages/about.<lang>.html` and `docs.<lang>.html`. Keep the `{placeholders}`, HTML tags and
`{{...}}` markers untouched, and run `cd web && bun test`: it checks the keys and placeholders against
English. See the Languages section of the README.

## Pull requests

Keep them focused, include tests, and update `docs/SPEC.md` for any protocol change (crypto
format or API changes must bump the spec version). By contributing you agree that your work is
licensed under AGPL-3.0-only.
