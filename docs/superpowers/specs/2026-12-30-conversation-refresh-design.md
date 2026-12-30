# Conversation view refresh

## Why

Long descriptions and long discussions were tiring to read: 13px text at line height 1.4, about 146 characters per
line, uneven Markdown spacing, and the same full-width box for every item, even an approval with no text.

## Design

- **Prose:** 15px / 1.6, about 98 characters per line, in a centred column. Markdown styles are shared through two
  variables (`--md-gap`, `--md-code`), so comments in the diff get the same fixes but stay compact at 13px.
- **Timeline:** avatars in a left gutter joined by a line. Reviews without text are one-line rows.
- **Order:** the description stays on top. Comments and reviews follow, newest first by default, with a switch
  (`settings.newestFirst`, kept per browser). The comment box sits at the newest end and is one line until focused or
  holding a draft. "Go to comments" skips the description. Newest first is an experiment: if it doesn't stick, flip
  the default.

## Not included

- Inline review threads under each review, as on GitHub: they stay in the diff.
- GitHub's other timeline events (commits, labels) and its sidebar.

## Approaches considered

1. **Restyle plus a light restructure of `Conversation.tsx`** (chosen): fixes the causes with no data changes.
2. Only a larger font: long lines and identical boxes remain.
3. GitHub's full timeline: more queries and more noise.
