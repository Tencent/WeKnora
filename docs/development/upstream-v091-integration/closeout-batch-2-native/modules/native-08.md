# Native continuation 8

Frozen source: bb8431d9c906371b325e2e71038877036375663b

fee252e936e6081046bff3f4619fea63aad62b22 — BETTER_LOCAL

Complete566-line actual diff read in1..320/321..566, including real-parent mounted pending-success/failure tests. Final reusable ResetPasswordDialog retains active/visible separation, concurrent submit lock, validation, explicit password fields, result announcement and independent popup styling. Later local caller moves reset from free-email global Access row to selected user row, with fixed email and OA-account exclusion; SystemSettings keeps UserManagement mounted via v-show across tabs.

Final UserManagement blocks page replacement/search while reset dialog is open or busy, preserves pending component owner across tab changes, passes busy-change and active separately, and drains pending search after unlock. Dialog clears passwords on visibility changes, retains pending submit while hidden by active=false, suppresses dismiss during submit and uses shared passwordPolicy. API POST still targets system/admin/users/reset-password under group SystemAdmin; handler validates server password policy, rejects own-password reset and passes through external-account protection. These backend gates are unchanged context, not a new credential-management implementation in this commit.

No reset, user mutation or browser/test invocation run. Password input is retained in reactive RAM during a pending operation; no claim of memory zeroization. Failure to load auth config falls back to simple frontend rules, while server policy remains authoritative. CreateUserDialog's one-time-password predecessor #3039 still requires its own full review.
