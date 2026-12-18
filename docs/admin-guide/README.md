# Froth AI Gateway — administrator UI handoff

Start with `Froth-AI-Gateway-Admin-UI-Guide.docx` or `Admin-UI-Guide.html`. The Word guide covers the inspected live UI, not just API/deployment instructions.

Included workflows: connections/model library, prompts/versions, configs/pipelines, guardrails, key issuance/import/revocation, users/roles, MFA and automation boundaries, usage/request traces/audits, System/license/branding, worker operations, Admin API and Portkey cutover/recovery.

Use `Portkey-Cutover-Checklist.csv` as an application-by-application acceptance template. All checklist rows start as Not started; this avoids treating a working chat test as completion of the entire migration.

The current KB config pc-kb-que-2ad49a is enabled with caching off. Other imported configs retain their separate blockers. The guide records UI/runtime gaps, including the missing inventory report, API-based worker/key-import workflows, localhost examples on System, and checking the deployed login flow before MFA enrollment.

No credentials, invitation secrets, customer prompts, database exports or screenshots are included. This documentation review did not alter live settings.

Validate extracted files with `sha256sum -c SHA256SUMS` on Linux or `shasum -a 256 -c SHA256SUMS` on macOS.
