const path=require('path'),fs=require('fs');
const {toHTML}=require(path.resolve(process.argv[2]));
const {chromium}=require('playwright');
(async()=>{const b=await chromium.launch();const p=await b.newPage({viewport:{width:3000,height:2000},deviceScaleFactor:2});
for(const f of process.argv.slice(3)){await p.setContent(toHTML(fs.readFileSync(f,'utf8')));await p.evaluate(()=>document.fonts.ready);
const o=f.replace(/\.ansi$/,'')+'.png';await p.locator('#term').screenshot({path:o});console.log(o);}await b.close();})();
