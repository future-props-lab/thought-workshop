import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {createRequire} from 'node:module';
import {readFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {createHash} from 'node:crypto';
const {test,expect}=createRequire(new URL('../web/package.json',import.meta.url))('@playwright/test');
const repo=fileURLToPath(new URL('../',import.meta.url)),sha=b=>createHash('sha256').update(b).digest('hex');
test('original local entry, historical originals and native editor',async({page,context},info)=>{
 info.annotations.push({type:'twp',description:'local-source.usable'});
 const runtimeFile=process.env.FPL_SOURCE_RUNTIME||resolve(repo,'.runtime/local-source.json'),q=JSON.parse(await readFile(runtimeFile,'utf8')),base=`http://127.0.0.1:${q.application_port}`;
 const publication=JSON.parse(await readFile(resolve(q.application_root,'source-publication.json'),'utf8'));
 const provider=JSON.parse(await readFile(resolve(q.application_root,'application-source-publication.json'),'utf8'));
 const report={checks:[],pageErrors:[],badResponses:[],modelsCalled:0,versions:{binarySHA256:sha(await readFile(q.application_binary)),coreMode:q.version===2?'embedded':'external-migration',...(q.core_binary?{coreBinarySHA256:sha(await readFile(q.core_binary))}:{}),webManifestSHA256:sha(await readFile(resolve(q.web_root,'.vite/manifest.json')))}};
 page.on('pageerror',e=>report.pageErrors.push(e.message));page.on('response',r=>{if(r.status()>=400&&new URL(r.url()).pathname.startsWith('/v1/'))report.badResponses.push({status:r.status(),path:new URL(r.url()).pathname.replace(/[a-f0-9-]{20,}/g,'<id>')})});
 page.on('request',r=>{if(r.method()==='POST'&&/\/(image-generations|video-generations|audio-generations|generation-batches)/.test(r.url()))report.modelsCalled++});
 const shot=async name=>info.attach(name,{body:await page.screenshot({fullPage:true}),contentType:'image/png'});
 const readyEditor=async()=>{await expect(page.getByLabel('笔记标题',{exact:true})).toBeVisible();await expect(page.getByLabel('笔记标题',{exact:true})).toBeEnabled();await expect(page.locator('.thought-save-state')).toContainText('已保存');};
 const closeSession=async()=>page.evaluate(async()=>{const r=await fetch('/v1/auth/me');if(!r.ok)return;const me=await r.json(),request={scope:JSON.stringify(['dsh-thought-workshop',me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));await Promise.all(request.pending)});
 const restart=async()=>{const run=promisify(execFile);await run(process.execPath,[resolve(repo,q.version===2?'scripts/application.mjs':'scripts/local-source.mjs'),'stop','--runtime',runtimeFile],{cwd:repo,timeout:240000});await run(process.execPath,[resolve(repo,q.version===2?'scripts/application.mjs':'scripts/local-source.mjs'),'start','--runtime',runtimeFile],{cwd:repo,timeout:240000});};
 let savedPath,savedValue,savedURL,sourceRecovery;
 const get=async path=>{const r=await context.request.get(base+path,{timeout:120000});expect(r.status(),path).toBe(200);return r};
 try{
  await test.step('Use the original local entry and verify account and source scope',async()=>{
   await page.goto(base+'/__desktop/entry');await expect(page.getByRole('button',{name:'本地进入',exact:true})).toBeVisible();await shot('local-entry');
   const login=page.waitForResponse(r=>new URL(r.url()).pathname==='/v1/app/local-session');await page.getByRole('button',{name:'本地进入',exact:true}).click();expect((await login).status()).toBe(200);await expect(page.getByRole('heading',{name:'我的知识库',exact:true})).toBeVisible();await expect(page).toHaveURL(base+'/apps/thought-workshop');
   const me=await(await get('/v1/auth/me')).json();expect(me.user.id).toBe(publication.account_id);expect(publication.scope).toBe('thought');await get('/v1/core/model-providers');report.checks.push('original identity, local desktop entry and original model catalogue');
   await page.goto(base+'/apps/thought-workshop');await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await shot('original-library');
  });
  await test.step('Open real original bytes through the authenticated provider',async()=>{
   const original=provider.Originals.find(x=>x.ByteSize>0&&x.ByteSize<8*1024*1024);expect(original).toBeTruthy();const r=await get(`/v1/files/${original.AssetID}/content`);expect(sha(await r.body())).toBe(original.ContentSHA256);report.checks.push('historical original full digest');
  });
  await test.step('Keep frozen upload results unknown with all staged bytes retained',async()=>{
   sourceRecovery=await(await get('/v1/thought-workshop/source-recovery')).json();expect(sourceRecovery).toEqual({pending_uploads:6,preserved_unknown:6,replayed:false});report.sourceRecovery=sourceRecovery;report.checks.push('six frozen uploads remain unknown, fully retained and never replayed');
  });
  await test.step('Open a preserved note and its attachment-bearing history',async()=>{
 const books=await(await get('/v1/thought-workshop/knowledge-bases')).json();const items=(books.items||books).filter(x=>!x.title.startsWith('本机迁入验收'));expect(items.length).toBeGreaterThan(0);report.originalKnowledgeBases=items.length;
 const notes=await(await get('/v1/thought-workshop/notes?knowledge_base_id='+encodeURIComponent(items[0].id)+'&limit=100')).json();const note=notes.items.find(x=>x.kind!=='multitable');expect(note).toBeTruthy();const before=await(await get(`/v1/thought-workshop/notes/${note.id}`)).json();
 await page.goto(`${base}/apps/thought-workshop/knowledge-bases/${note.knowledge_base_id}/documents/${note.id}`);await expect(page.getByLabel('笔记标题',{exact:true})).toBeVisible();await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await expect(page.locator('.thought-image').first()).toBeVisible();await expect.poll(async()=>page.locator('.thought-image img').evaluateAll(xs=>xs.filter(x=>x.complete&&x.naturalWidth>0).length),{timeout:120000}).toBeGreaterThan(0);await expect(page.getByText('正在加载表格视图…',{exact:true})).toHaveCount(0,{timeout:120000});await expect(page.locator('.multitable-embed').first()).toContainText('已加载 20 / 20 条记录',{timeout:120000});await shot('historical-note');report.checks.push('historical attachment decoded and original embedded table displayed all 20 source records');const after=await(await get(`/v1/thought-workshop/notes/${note.id}`)).json();expect(after.document).toEqual(before.document);report.checks.push('preserved knowledge bases, note content and original attachments');
});

  await test.step('Create a separate knowledge base and save a note through the native UI',async()=>{
   await page.goto(base+'/apps/thought-workshop');await page.getByRole('button',{name:'创建知识库',exact:true}).click();const title='本机迁入验收 '+new Date().toISOString();await page.getByLabel('名称或内容',{exact:true}).fill(title);const created=page.waitForResponse(r=>r.request().method()==='POST'&&new URL(r.url()).pathname==='/v1/thought-workshop/knowledge-bases');await page.getByRole('button',{name:'确认',exact:true}).click();const book=await(await created).json();expect(book.id).toBeTruthy();
   await expect(page.getByLabel('笔记标题',{exact:true})).toBeVisible();await page.getByLabel('笔记标题',{exact:true}).fill('迁入后的独立验收笔记');const editor=page.locator('.tiptap[contenteditable="true"]');await expect(editor).toBeVisible();await editor.fill('本地进入、原件与编辑保存验收。');await page.keyboard.press('ControlOrMeta+s');
   const noteID=book.home_note_id;expect(noteID).toBeTruthy();savedPath='/v1/thought-workshop/notes/'+noteID;await expect.poll(async()=>JSON.stringify((await(await get(savedPath)).json()).document)).toContain('本地进入、原件与编辑保存验收。');savedValue=(await(await get(savedPath)).json()).document;savedURL=page.url();report.checks.push('created own knowledge base and saved native rich text');
   await page.getByRole('button',{name:'笔记更多操作',exact:true}).click();const downloading=page.waitForEvent('download');await page.getByRole('menuitem',{name:'导出 Markdown',exact:true}).click();const download=await downloading;expect(await download.failure()).toBeNull();const path=info.outputPath('new-note.md');await download.saveAs(path);const bytes=await readFile(path);expect(bytes.toString()).toContain('本地进入、原件与编辑保存验收。');await info.attach('markdown-note',{path,contentType:'text/markdown'});report.markdownSHA256=sha(bytes);report.checks.push('actual native Markdown export');await shot('new-note-saved');
  });
  await test.step('Inspect the editor in both themes and both viewport sizes',async()=>{
   for(const [width,height,theme] of [[1440,1000,'light'],[1440,1000,'dark'],[390,844,'dark'],[390,844,'light']]){
    await page.setViewportSize({width,height});await page.evaluate(theme=>{localStorage.setItem('future_props_theme',theme)},theme);await readyEditor();await closeSession();await page.reload();await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await expect(page.locator('html')).toHaveAttribute('data-theme',theme);await readyEditor();await shot(`${width}-${theme}`);
    expect(await page.locator('body').evaluate(e=>e.scrollWidth<=Math.max(e.clientWidth,window.innerWidth)+2)).toBe(true);
   }
   report.checks.push('native editor wide/narrow and light/dark');
  });
  await test.step('Keep the saved edit through reload and a normal same-root service restart',async()=>{
   await readyEditor();await closeSession();await page.reload();await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);await readyEditor();expect((await(await get(savedPath)).json()).document).toEqual(savedValue);await closeSession();await page.goto('about:blank');await restart();await page.goto(savedURL);await page.waitForLoadState('domcontentloaded');await page.evaluate(()=>document.fonts.ready);expect((await(await get(savedPath)).json()).document).toEqual(savedValue);await readyEditor();await shot('after-normal-restart');report.checks.push('reload and public CLI same-root stop/start preserved new content');
  });
  expect(await(await get('/v1/thought-workshop/source-recovery')).json()).toEqual(sourceRecovery);
  expect(report.pageErrors).toEqual([]);expect(report.badResponses).toEqual([]);expect(report.modelsCalled).toBe(0);
 }finally{
  await page.evaluate(async()=>{const r=await fetch('/v1/auth/me');if(!r.ok)return;const me=await r.json(),request={scope:JSON.stringify(['dsh-thought-workshop',me.user.id]),pending:[]};window.dispatchEvent(new CustomEvent('fpl:close-editor-session',{detail:request}));await Promise.all(request.pending)}).catch(()=>{});
  await info.attach('acceptance-summary',{body:Buffer.from(JSON.stringify(report,null,2)),contentType:'application/json'});
 }
});
