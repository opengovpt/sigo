---
name: sigo
description: Work in SIGO for a Portuguese training entity. Use when the user asks about their training actions, courses, modules, trainees or enrolments in SIGO, or wants to register them in SIGO, for example from a spreadsheet or a list of people.
---

SIGO's tools come from the entity's sigod connector, and their names start with `sigo_`. If they are missing, tell the user
to add sigod as a connector, as https://github.com/septagon-oss/sigo#ais explains, and stop.

To answer a question, read: `sigo_list_actions`, `sigo_list_courses`, `sigo_list_modules`, `sigo_find_trainees` and
`sigo_find_enrolments`. Finding a person needs their SIGO number, NIF, document number or name. When a result says
`"partial": true`, narrow the filters before you count or conclude anything.

To register modules, courses, training actions or trainees from the user's files:

1. Read the file and map its columns to the rows of the matching `sigo_prepare_…_import` tool. Dates are 2006-01-02.
2. Take codes such as countries, concelhos, document types, CNAEF areas and funding systems from `sigo_get_list`. When a
   value fits no code, ask the user rather than guess.
3. Prepare the import. If sigod answers with problems, fix what the file makes certain and ask the user about the rest.
   Each problem names its row and field.
4. When sigod answers with a preview, give the user its id, the number of rows and the address of its file. Nothing has
   reached SIGO yet. A person confirms the preview with sigod's approver token, outside this conversation: never ask
   for that token, and never try to confirm.
5. Later, `sigo_get_import` shows whether the import was sent and what SIGO answered.

Enrolments and results cannot be imported; a person types them in SIGO.

The rows hold people's personal data. Show the user only what the task needs, and write nothing about them to files
unless the user asks.
