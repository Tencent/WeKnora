# Trust & denouncement list for Tencent/WeKnora.
#
# Repository collaborators with OWNER / MEMBER / COLLABORATOR association (and
# logins in .github/TRIAGE_EXEMPTIONS.td) are automatically trusted and do not
# need to be duplicated here.
#
# Syntax (one entry per line, no inline comments):
#   github:<username>                    Trusted external contributor (vouch:trusted)
#   -github:<username> <reason>          Denounced / banned account (vouch:denounced)
#
# Effects:
#   - Vouched contributors are exempt from the 3-PR rate/open limits and the
#     7-day conflict auto-close window, and may open focused small feature PRs.
#   - Denounced accounts have newly opened issues and PRs closed automatically.
#
# Keep entries sorted alphabetically by username (case-insensitive).
# Only the trusted upstream `main` copy applies; PR edits to this file never
# grant trust or bypass triage.
