import assert from 'node:assert/strict'
import { spawnSync, execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const dir = mkdtempSync(join(tmpdir(),'learning-'))
const record = (data,ok = true) => {
  const result = spawnSync(process.execPath,[fileURLToPath(new URL('journal.mjs',import.meta.url))],{
    input:JSON.stringify({dir,widget:'one',...data}),encoding:'utf8'
  })
  assert.equal(result.status === 0,ok,result.stderr)
  return result.stdout
}
try {
  const title = 'Check', body = 'Test </script> $&'
  const card = {kind:'quiz',title,body,options:['One','Two'],multiSelect:true}
  const template = readFileSync(new URL('card.html',import.meta.url),'utf8')
  const html = template.replace('__CARD__',() => JSON.stringify(card).replaceAll('<','\\u003c')) + `<script>
    const sent = []
    window.pi = {send:async value => sent.push(value)}
    find('button').click()
    choices.forEach(input => input.click())
    editor.value = ' Reason '
    find('button').click(); find('button').click()
    if (sent.length === 1 && find('article').textContent === body) document.body.textContent = JSON.stringify(sent[0])
  </script>`
  const dom = execFileSync(process.env.CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',[
    '--headless','--dump-dom',`--user-data-dir=${dir}/profile`,'data:text/html;charset=utf-8,'+encodeURIComponent(html)
  ],{encoding:'utf8',stdio:['ignore','pipe','pipe'],timeout:15000})
  const reply = JSON.parse(dom.match(/<body>(\{.*\})<\/body>/)[1])
  assert.deepEqual(reply,{status:'answered',selected:[1,2],text:'Reason'})
  record({card:{...card,stage:'probe',correct:[2,1]}})
  record({reply,widget:'wrong'},false)
  assert.match(record({reply}),/\*\*Correct/)
  record({reply},false)
  record({card:{kind:'lesson',title,body}})
  record({card:{kind:'explain',title,body,expected:'terms'}})
  record({reply,verdict:'A'})
  record({card:{kind:'problem',title,body,targets:['a'],mode:'recall',modelSolution:'Solution text'}})
  record({reply:{status:'hint'}})
  record({reply})
  const journal = readFileSync(join(dir,'journal.md'),'utf8')
  assert.doesNotMatch(journal,/Solution text|Quiz/)
  assert.match(readFileSync(join(dir,'journal-probes.md'),'utf8'),/Reason/)
  assert.match(record({outcome:'solved'}),/Solution text/)
  record({outcome:'solved'},false)
} finally {
  rmSync(dir,{recursive:true,force:true})
}
