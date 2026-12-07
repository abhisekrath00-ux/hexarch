// Every page at 768 and 390 px: no horizontal overflow. Needs `hexarch lab` on 127.0.0.1:18080.
const p=require('puppeteer-core');
const document_pages=['start','dashboard','enclosure','sets','files','search','alerts','jobs','policies','ingest','users','network','logs','integrations','deletions','audit','ha','crypt','settings','guides'];
(async()=>{
const b=await p.launch({executablePath:'/usr/bin/google-chrome',args:['--no-sandbox']});
const pg=await b.newPage();
for (const w of [768,390]) {
 await pg.setViewport({width:w,height:900});
 await pg.goto('http://127.0.0.1:18080/',{waitUntil:'networkidle2'});
 if(await pg.$('input[type=password]')){
  const ins=await pg.$$('input'); await ins[0].type('admin'); await pg.type('input[type=password]','Lab-Passw0rd!2026'); await pg.keyboard.press('Enter'); await new Promise(r=>setTimeout(r,2500));
 }
 for (const pgn of [...document_pages]) {
  await pg.evaluate(n=>{const a=document.querySelector('.nav a[data-p='+n+']'); a&&a.click()},pgn); await new Promise(r=>setTimeout(r,1200));
  const ov=await pg.evaluate(()=>document.documentElement.scrollWidth-window.innerWidth);
  console.log(ov>2?'[FAIL]':'[ ok ]',w+'px',pgn,'overflow',ov); if(ov>2) process.exitCode=1;
  
 }
}
await b.close();})();
