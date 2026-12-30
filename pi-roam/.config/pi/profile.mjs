import { existsSync, readFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { pathToFileURL } from 'node:url'

const bundled = new URL('../../../pi/.pi/agent/extensions/interactive-subagents/', import.meta.url)
const root = existsSync(bundled) ? bundled : pathToFileURL(`${homedir()}/.pi/agent/extensions/interactive-subagents/`)
const { parseAgentDefinition } = await import(new URL('pi-extension/subagents/agent-definitions.mjs', root))
const roles = ['worker', 'scout', 'researcher', 'research-orchestrator', 'professor', 'reviser',
  'tuicr-review', 'mission-commander', 'mission-captain', 'mission-worker']

function definition(name) {
  const file = new URL(`agents/${name}.md`, root)
  return parseAgentDefinition(readFileSync(file, 'utf8'), name)
}

const widgets = ['pi__html_widgets__widget', 'pi__things__workspace']
const mappings = {
  grep: ['aviral__files__tools'], find: ['aviral__files__tools'], ls: ['aviral__files__tools'], mission: [], tool_search: [], mcp: [],
  web_search: ['aviral__rex__tools'], web_fetch: ['aviral__rex__tools'],
  ask_user_question: widgets, quiz: widgets, explain: widgets, problem: widgets, conclude: widgets,
  lesson: widgets, nvim_open: ['pi__terminals__tools'], mermaid: ['read'],
  tuicr: ['read'], tuicr_reply: ['read']
}

function profile(name) {
  const d = definition(name)
  const legacy = (d.tools ?? 'read, write, edit, bash').split(/,\s*/)
  const tools = [...new Set(legacy.flatMap(t => mappings[t] ?? [t]))]
  if (name === 'tuicr-review') tools.push('pi__terminals__tools')
  const children = d.subagentAgents ?? []
  const task = [d.body, 'Pi Roam overrides for this role and its skills:',
    'Use this native tab. Do not start another agent runtime. End with a final answer, not an exit command.',
    'Use Code Mode api() for namespaces. Replace ask_question with pi__subagents__tools__send to main.',
    d.skills && `Read these skills before work: ${d.skills}. Use their role mode, not their launcher.`,
    children.length ? `Only main can spawn. Request only ${children.join(', ')} via pi__subagents__tools__send({to:"main", message: ...}) without wait. Include role, assignment, context and folder per child. End the turn with “Delegation pending”. Main sends back reports. Never poll.` : 'Do not delegate.',
    'Use aviral__files__tools for grep, find and ls. Use the mission CLI only with verified authorization. Use Mermaid text for diagrams.',
    !legacy.includes('bash') && 'Use read and file discovery only for inspection. Never request shell access.',
    legacy.includes('web_fetch') && 'Use only aviral__rex__tools__web_search and aviral__rex__tools__web_fetch as permitted by this role. If unavailable, report gaps. Never invent citations.',
    tools.includes(widgets[0]) && 'Use ask for ask_user_question. Send main each pending widget ID and your tab name before ending the turn. Main forwards widget events. Wait for the person.',
    ['professor', 'reviser'].includes(name) && 'Read ~/.config/pi/skills/learning/SKILL.md and each named instrument skill. On resume read journal.md, journal-probes.md and .learning.json for the pending widget ID. Learning logs cards, not vault updates.',
    name === 'professor' && 'Use lesson, quiz and explain in the absolute professor-lessons/<task>/ directory beside session.md. Use roam-editor instead of nvim_open.',
    name === 'reviser' && 'Use problem and conclude in ~/.local/state/pi/learning/<Roam session id>/ (expand ~).',
    name.startsWith('mission-') && 'Read missions. Never invent an actor, source message or CLI seat. Stop if required briefing, environment or authorization is missing. Do not assume automatic wakeups.',
    name === 'tuicr-review' && 'Use roam-editor for native terminals and the tuicr skill and CLI instead of extension tools. Never assume a watcher. Check comments on request.',
  ].filter(Boolean).join('\n')
  return { name, task, tools, context: 'fresh', thinking: d.thinking, children, interactive: !d.autoExit }
}

const name = process.argv[2]
if (!name) console.log(JSON.stringify(Object.fromEntries(roles.map(r => [r, definition(r).description]))))
else if (roles.includes(name)) console.log(JSON.stringify(profile(name)))
else {
  console.error('Unknown profile')
  process.exitCode = 1
}
