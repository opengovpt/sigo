# Security

sigod works inside a state system that holds people's personal data, with a real entity's account.
Report any weakness privately.

## Reporting

Use **Report a vulnerability** on this repository's Security tab. GitHub keeps the report private
between you and the maintainers. Do not open a public issue for it. Leave real people's data and real
credentials out of the report, and describe the problem with made-up values or the fake SIGO
(`sigod fake`).

We answer within a week, and say what we will do and when.

Examples of what to report:

- sigod sends SIGO a request outside its fixed list (see the README), or changes a field SIGO
  rendered;
- an import reaches SIGO without the approver's token, more than once, or with a file other than the
  one a person confirmed;
- an MCP client can confirm an import;
- a password, token or person's data reaches a log, an error message or a file sigod keeps.

## Running sigod safely

- Keep the SIGO account and the approver's token in a secret manager, never in a file in plain text or
  in shell history.
- The reader's token reads people's data. Keep it in the settings of the AI clients that use it, or in a
  variable they read, and never in a file you share.
- The approver's token belongs to a person. Never give it to an AI, an MCP client or a program that runs
  unattended.
- sigod listens on 127.0.0.1. Put TLS in front of it before you open it to a network.
- Each sigod serves one entity, with that entity's own SIGO account.
- Only the latest release gets fixes.
