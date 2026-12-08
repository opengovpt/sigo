# SIGO plugin

Lets Claude work in SIGO, the Portuguese state system where training entities register training actions and
trainees, through the entity's own [sigod](https://github.com/septagon-oss/sigo).

## Use it

1. Run sigod for your entity, and add it to Claude as a connector, as the
   [sigod README](https://github.com/septagon-oss/sigo#ais) explains.
2. Install this plugin. In Claude or Cowork, open **Customize > Plugins**, choose **Add > Add marketplace**, enter
   `https://github.com/septagon-oss/sigo`, and install **SIGO**. In Claude Code:

   ```
   /plugin install sigo --marketplace septagon-oss/sigo
   ```

3. Ask Claude about your training actions, trainees or enrolments, or give it a spreadsheet of trainees and ask it
   to register them in SIGO.

Claude checks the rows with sigod and answers with a preview. Nothing reaches SIGO until a person confirms the
preview with sigod's approver token, which Claude never has.

## Data

The plugin itself holds no data and sends none. Claude sends your questions and rows to your own sigod, which reads
and writes SIGO with your entity's account. What sigod answers, including trainees' names and numbers, reaches
Claude.

Apache-2.0.
