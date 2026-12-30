// Run with node test.mjs. Set CHROME to override the macOS executable.
import { readFileSync, mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { execFileSync } from 'node:child_process'
import assert from 'node:assert/strict'

const template = readFileSync(new URL('ask.html', import.meta.url), 'utf8')
const choices = [{label:'PDF (Recommended)', value:'pdf'}, {label:'HTML'}]
const profile = mkdtempSync(`${tmpdir()}/ask-`)
try {
  for (const [options, multiSelect, action, expected] of [
    [undefined, false, 'editor.value=" Text "', 'text:Text'],
    [choices, false, 'inputs[1].click(); inputs[0].click()', 'single-select:pdf'],
    [choices, true, 'inputs[1].click(); inputs[0].click(); find("div").lastChild.click(); editor.value="CSV"', 'multi-select:pdf,HTML,CSV'],
  ]) {
    const prompt = {question:'</script> $&', options, multiSelect}
    const html = template.replace('__QUESTION_JSON__', () => JSON.stringify(prompt).replaceAll('<', '\\u003c')) + `<script>
      const sent = []
      window.pi = {send: async result => sent.push(result)}
      const submit = find('button')
      submit.click()
      if (sent.length || document.body.scrollWidth > innerWidth) throw Error('validation or overflow')
      ${action}
      submit.click(); submit.click()
      const [result] = sent
      if (sent.length === 1 && result.question === find('h1').textContent)
        document.body.textContent = result.mode + ':' + result.answers.map(a => a.value)
    </script>`
    const dom = execFileSync(process.env.CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', [
      '--headless', '--dump-dom', '--window-size=320,650', `--user-data-dir=${profile}`,
      'data:text/html;charset=utf-8,' + encodeURIComponent(html)
    ], {encoding:'utf8', stdio:['ignore','pipe','pipe'], timeout:15000})
    assert.ok(dom.includes(`<body>${expected}</body>`), dom.slice(-500))
  }
} finally { rmSync(profile, {recursive:true, force:true}) }
