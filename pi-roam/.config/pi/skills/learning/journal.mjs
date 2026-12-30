import { appendFileSync, existsSync, mkdirSync, readFileSync, unlinkSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const {dir, widget, card, reply, verdict, outcome} = JSON.parse(readFileSync(0, 'utf8'))
const pending = join(dir, '.learning.json')
const active = existsSync(pending) && JSON.parse(readFileSync(pending, 'utf8'))
const item = card || active?.card
if (!widget || !item || (card ? active : widget !== active.widget)) throw Error('Check the pending widget')
const {kind,title,body,details,stage,options = [],correct,explanation,modelSolution} = item
const practice = kind === 'problem'
const probe = ['quiz','explain'].includes(kind) && stage === 'probe'
const file = join(dir, probe ? 'journal-probes.md' : 'journal.md')
const stamp = new Date().toISOString().slice(0,16).replace('T',' ') + ' UTC'
const lines = []
let close = false
if (card) {
  if (!['lesson','quiz','explain','problem'].includes(kind) || !body?.trim() || !title?.trim()) throw Error('Invalid card')
  if (kind === 'quiz' && !(correct?.length && correct.every(i => Number.isInteger(i) && options[i-1]) && (card.multiSelect || correct.length === 1))) throw Error('Check answer indices')
  if (kind === 'explain' && !card.expected || practice && (!modelSolution || !card.targets?.length || !card.mode)) throw Error('Missing grading data')
  mkdirSync(dir,{recursive:true})
  if (kind !== 'lesson') writeFileSync(pending,JSON.stringify({widget,card}),{flag:'wx',mode:0o600})
  lines.push(`## ${title}`, `_${kind[0].toUpperCase()+kind.slice(1)} · ${stamp}_`,body,details,
    options.map((value,i) => `${i+1}. ${value}`).join('\n'))
} else if (outcome) {
  if (!practice || !['solved','unsolved','dismissed'].includes(outcome)) throw Error('No matching problem or outcome')
  lines.push(`**Outcome:** ${outcome}`,verdict,'**Solution:**',modelSolution)
  close = true
} else {
  const {status,text,selected = []} = reply
  lines.push(`**Response:** ${status}`,text && text.split('\n').map(line => `> ${line}`).join('\n'))
  if (status === 'answered' && kind === 'quiz') {
    const right = selected.length === correct.length && correct.every(i => selected.includes(i))
    lines.push(`**Selected:** ${selected.join(', ')}`,`**${right ? 'Correct' : 'Incorrect'}** · Answer: ${correct.join(', ')}`,explanation)
  }
  if (status === 'answered' && kind === 'explain' && !verdict) throw Error('Grade against expected claims first')
  lines.push(verdict)
  close = !practice
}
const entry = lines.filter(Boolean).join('\n\n')
const header = existsSync(file) ? '' : probe ? '# Probe log\n' : '# Lesson journal\n'
appendFileSync(file, header + (card ? '\n---\n\n' : '\n') + entry + '\n')
if (close) unlinkSync(pending)
console.log(entry)
