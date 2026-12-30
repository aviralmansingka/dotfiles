---
name: ask
description: Ask one interactive question in Pi Roam. Use for /ask, ask_user_question, missing requirements, decisions, preferences or confirmation before work continues. Show choices, multiple selection or a text field in a native HTML widget.
---

# Ask one question

If `ask_user_question` is an offered tool, call it directly. It makes and shows the same form.
Otherwise make the widget with the code below.

Use the `simple` skill for all prompt text. Ask one question at a time.
Do not ask for secrets. The session keeps the question and the answer.

In Code Mode, read `api("pi__html_widgets__widget", "pi__things__workspace__open")` and
`describeNamespace("pi__html_widgets__widget")` first. Then adapt this example.
Use the absolute path to `ask.html` beside this skill if the installation path differs.

```js
const prompt = {
  question: "Where do you want to save the report?",
  details: "The team can read files in the project folder.",
  options: [
    {label: "Project folder (Recommended)", value: "project", description: "Share the report with the team."},
    {label: "Personal folder", value: "personal"}
  ],
  multiSelect: false
}
const template = await tools.read({path: "/Users/aviral/.config/pi/skills/ask/ask.html"})
const html = template.replace('__QUESTION_JSON__', () => JSON.stringify(prompt).replaceAll('<', '\\u003c'))
const {widget} = await tools.pi__html_widgets__widget__make({name: "Ask", html})
await tools.pi__things__workspace__open({thing: widget})
return widget
```

- Only `question` is mandatory. Omit `options` for free text. Each option needs a label.
- Put a recommendation first. End its label with `(Recommended)`. Do not add Other. The form adds it.
- Use `multiSelect: true` only for multiple answers to one question.
- Make the widget in the session, not a workspace. If widgets are unavailable, ask in chat.
- Stop the turn after you show the form. Do not poll or guess. Accept a direct chat answer too.

`pi.send` delivers a `<widget-send>` message to the main agent. Match the widget ID to the pending question.
For `answered`, use `answers` in display order. Option indices start at 1. Values default to labels.
For `cancelled`, stop. For `explain`, explain each concept and the effect of each choice in simple English.
Wait for confirmation that the person understands. Then show the same question and choices in a new widget.
