async function api(path, opts={}) {
  const r = await fetch(path, {headers:{'Content-Type':'application/json'}, ...opts});
  const t = await r.text();
  let d; try { d = JSON.parse(t); } catch { d = t; }
  if (!r.ok) throw new Error(typeof d==='string'?d:(d.error||JSON.stringify(d)));
  return d;
}
function esc(s){return (s||'').replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replaceAll('"','&quot;')}
function formatMeta(raw){ try{ const o=JSON.parse(raw); return Object.entries(o).filter(([,v])=>v!==''&&v!=null&&!(Array.isArray(v)&&!v.length)).map(([k,v])=>`${k}: ${Array.isArray(v)?v.join(', '):v}`).join('\n'); }catch(_){ return raw; } }
function openExternal(url){
  try{
    if(window.facebookAuto && window.facebookAuto.openExternal){ window.facebookAuto.openExternal(url); return false; }
    if(window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.openExternal){ window.webkit.messageHandlers.openExternal.postMessage(url); return false; }
    if(window.nvSend){ window.nvSend('openExternal', JSON.stringify(url)); return false; }
  }catch(_){ }
  fetch('/api/open-external',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({url})}).catch(()=>{ try{ window.open(url,'_blank','noopener,noreferrer'); }catch(_){} });
  return false;
}
let draftView='unposted';
function setDraftView(view){
  draftView=view==='posted'?'posted':'unposted';
  document.getElementById('viewUnposted').classList.toggle('active', draftView==='unposted');
  document.getElementById('viewPosted').classList.toggle('active', draftView==='posted');
  const filter=document.getElementById('draftFilter');
  filter.style.display = draftView==='posted' ? 'none' : '';
  if(draftView==='posted') filter.value='unposted';
}
function tab(name){
  document.querySelectorAll('nav button').forEach(b=>b.classList.toggle('active', b.dataset.tab===name));
  document.querySelectorAll('.tab').forEach(s=>s.classList.toggle('active', s.id==='tab-'+name));
  if(name==='drafts') loadDrafts(); if(name==='prompts') loadPrompts(); if(name==='schedule') loadSchedule(); if(name==='stats') loadStats();
}
async function loadStatus(){
  const s=await api('/api/status');
  document.getElementById('status').textContent=`Pending ${s.counts.pending} · Approved ${s.counts.approved} · Posted ${s.counts.posted} · Failed ${s.counts.failed}`;
}
async function loadDrafts(){
  const filter=document.getElementById('draftFilter').value;
  const st = draftView==='posted' ? 'posted' : (filter||'unposted');
  const rows=await api('/api/drafts?status='+encodeURIComponent(st));
  const el=document.getElementById('drafts'); el.innerHTML='';
  if(!rows || !rows.length){ el.innerHTML=`<div class="panel"><p class="meta">No ${draftView} drafts.</p></div>`; return; }
  for(const d of rows){
    const posted = d.status==='posted';
    const isPosting = d.status==='posting';
    const locked = posted || isPosting;
    const div=document.createElement('div'); div.className='card'+(d.status==='approved'?' approved':'')+(posted?' posted':'')+(isPosting?' posting':'');
    const canPost = d.status === 'approved';
    let actions;
    if(posted){
      actions = `<button id="del-${d.id}" onclick="deleteDraft(${d.id})" class="danger">Delete</button>`;
    }else if(isPosting){
      actions = `<button id="post-${d.id}" class="primary" disabled><span class="spinner"></span>Posting…</button>`;
    }else{
      actions = `
        <button id="save-${d.id}" onclick="saveDraft(${d.id})">Save</button>
        <button id="approve-${d.id}" onclick="approveDraft(${d.id})">Approve</button>
        ${canPost?`<button id="post-${d.id}" class="primary" onclick="postDraft(${d.id})">Post now</button>`:''}
        <button id="archive-${d.id}" onclick="archiveDraft(${d.id})">Archive</button>
        <button id="genimg-${d.id}" onclick="genImage(${d.id})">Generate image</button>
        <button id="del-${d.id}" onclick="deleteDraft(${d.id})" class="danger">Delete</button>
      `;
    }
    div.innerHTML=`<h3>#${d.id} <span class="badge ${esc(d.status)}">${esc(d.status)}</span> ${esc(d.prompt_name||'')}</h3>
      <small>${esc(d.created_at||'')} ${d.fb_permalink?`<a href="${esc(d.fb_permalink)}" data-external="1" onclick="return openExternal(this.href)">facebook</a>`:''}</small>
      <textarea rows="6" id="text-${d.id}" ${locked?'readonly':''}>${esc(d.text||'')}</textarea>
      <div class="row"><label>Image <input id="img-${d.id}" value="${esc(d.image_path||'')}" style="width:420px" ${locked?'readonly':''}></label><label>Special time <input id="sch-${d.id}" value="${esc(d.scheduled_at||'')}" placeholder="2026-11-29T13:00:00Z" style="width:220px" ${locked?'readonly':''}></label></div>
      <div class="actions">${actions}</div>
      <div class="action-status${isPosting?' posting':''}" id="status-${d.id}">${isPosting?'Posting… please wait, this can take a few minutes.':''}</div>
      <div class="meta">image_source=${esc(d.image_source||'none')} scheduled=${esc(d.scheduled_at||'')} ${d.posted_at?`posted=${esc(d.posted_at)}`:''} ${d.fb_post_id?`fb=${esc(d.fb_post_id)}`:''}</div>
      ${d.generation_meta_json?`<details><summary>Generation meta</summary><pre>${esc(formatMeta(d.generation_meta_json))}</pre></details>`:''}
      ${d.error?`<pre>${esc(d.error)}</pre>`:''}`;
    el.appendChild(div);
  }
}
function setActionStatus(id,msg,ok=true){const el=document.getElementById('status-'+id); if(!el) return; el.textContent=msg; el.className='action-status '+(ok?'ok':'err'); if(ok) setTimeout(()=>{if(el.textContent===msg) el.textContent='';},3000);}
async function withBtn(id,label,work){
  const btn=document.getElementById(id); const old=btn?.textContent; if(btn){btn.disabled=true; btn.textContent=label;}
  try{ await work(); if(btn){btn.textContent='Done'; setTimeout(()=>{if(btn.textContent==='Done'){btn.textContent=old; btn.disabled=false;}},1200);} else return; }
  catch(e){ if(btn){btn.disabled=false; btn.textContent=old;} throw e; }
}
async function saveDraft(id){
  try{ await withBtn('save-'+id,'Saving…', async()=>{
    await api('/api/drafts/'+id,{method:'PUT',body:JSON.stringify({text:document.getElementById('text-'+id).value,image_path:document.getElementById('img-'+id).value,scheduled_at:document.getElementById('sch-'+id).value,special_schedule:document.getElementById('sch-'+id).value?'1':''})});
    await loadDrafts(); await loadStatus();
  }); }catch(e){ setActionStatus(id,'Save failed: '+e.message,false); alert('Save failed: '+e.message); }
}
async function approveDraft(id){
  try{ await withBtn('approve-'+id,'Approving…', async()=>{ await api('/api/drafts/'+id+'/approve',{method:'POST'}); await loadDrafts(); await loadStatus(); }); }
  catch(e){ setActionStatus(id,'Approve failed: '+e.message,false); alert('Approve failed: '+e.message); }
}
async function archiveDraft(id){
  try{ await withBtn('archive-'+id,'Archiving…', async()=>{ await api('/api/drafts/'+id+'/archive',{method:'POST'}); await loadDrafts(); await loadStatus(); }); }
  catch(e){ setActionStatus(id,'Archive failed: '+e.message,false); alert('Archive failed: '+e.message); }
}
async function genImage(id){
  const status=document.getElementById('status'); const sold=status.textContent; status.textContent='Generating image… this can take a minute.';
  try{ await withBtn('genimg-'+id,'Generating…', async()=>{ await api('/api/drafts/'+id+'/generate-image',{method:'POST'}); await loadDrafts(); }); setActionStatus(id,'Image generated.'); }
  catch(e){ setActionStatus(id,'Image generation failed: '+e.message,false); alert('Generate image failed: '+e.message); }
  finally{ await loadStatus().catch(()=>{status.textContent=sold;}); }
}
const postLocks=new Set();
const postTimers=new Map();
function startPostProgress(id){
  const card=document.getElementById('status-'+id)?.closest('.card');
  if(card){ card.classList.add('posting'); card.querySelectorAll('button').forEach(b=>{b.disabled=true;}); }
  const btn=document.getElementById('post-'+id);
  if(btn){ btn.disabled=true; btn.innerHTML='<span class="spinner"></span>Posting…'; }
  const started=Date.now();
  const tick=()=>{
    const secs=Math.max(0,Math.round((Date.now()-started)/1000));
    const msg=`Posting draft #${id}… ${secs}s elapsed. Generating the image can take a few minutes.`;
    const st=document.getElementById('status-'+id);
    if(st){ st.className='action-status posting'; st.textContent=msg; }
    const global=document.getElementById('status');
    if(global) global.textContent=`Posting draft #${id}… ${secs}s`;
  };
  tick();
  postTimers.set(id,setInterval(tick,1000));
}
function stopPostProgress(id){
  const t=postTimers.get(id);
  if(t){ clearInterval(t); postTimers.delete(id); }
}
function confirmAction(message,confirmLabel='Confirm'){
  return new Promise(resolve=>{
    const wrap=document.createElement('div');
    wrap.className='modal-backdrop';
    wrap.innerHTML=`<div class="modal" role="dialog" aria-modal="true">
      <p class="modal-message">${esc(message)}</p>
      <div class="actions"><button class="primary" id="modal-confirm">${esc(confirmLabel)}</button><button id="modal-cancel">Cancel</button></div>
    </div>`;
    document.body.appendChild(wrap);
    const done=v=>{ wrap.remove(); document.removeEventListener('keydown',onKey); resolve(v); };
    const onKey=e=>{ if(e.key==='Escape') done(false); };
    wrap.querySelector('#modal-confirm').onclick=()=>done(true);
    wrap.querySelector('#modal-cancel').onclick=()=>done(false);
    wrap.addEventListener('click',e=>{ if(e.target===wrap) done(false); });
    document.addEventListener('keydown',onKey);
    wrap.querySelector('#modal-confirm').focus();
  });
}
async function postDraft(id){
  if(postLocks.has(id)) return;
  if(!await confirmAction(`Post draft #${id} to Facebook now?`,'Post now')) return;
  if(postLocks.has(id)) return;
  postLocks.add(id);
  const status=document.getElementById('status'); const sold=status?.textContent||'';
  startPostProgress(id);
  try{
    const res=await api('/api/drafts/'+id+'/post',{method:'POST'});
    stopPostProgress(id);
    if(status) status.textContent=`Draft #${id} posted.`;
    await loadStatus();
    setDraftView('posted');
    await loadDrafts();
    if(res && res.replacement_draft){
      setActionStatus(id,`Posted. Replacement draft #${res.replacement_draft.id} created.`);
    }else{
      setActionStatus(id,'Posted to Facebook.');
    }
  }catch(e){
    stopPostProgress(id);
    if(status) status.textContent=sold;
    try{ await loadDrafts(); }catch(_){ }
    await loadStatus().catch(()=>{});
    setActionStatus(id,'Post failed: '+e.message,false);
    alert('Post failed: '+e.message);
  }finally{
    stopPostProgress(id);
    postLocks.delete(id);
  }
}
async function deleteDraft(id){
  const ok = window.confirm(`Delete draft #${id}? This cannot be undone.`);
  if(!ok){
    const btn=document.getElementById('del-'+id);
    if(btn && btn.dataset.armed!=='1'){ btn.dataset.armed='1'; btn.textContent='Click again to delete'; setTimeout(()=>{btn.dataset.armed='0'; btn.textContent='Delete';}, 3000); return; }
    if(!btn || btn.dataset.armed!=='1') return;
  }
  const btn=document.getElementById('del-'+id); if(btn){btn.disabled=true; btn.textContent='Deleting...';}
  try{
    await api('/api/drafts/'+id+'/delete',{method:'POST'});
    await loadDrafts(); await loadStatus();
  }catch(e){ alert('Delete failed: '+e.message); if(btn){btn.disabled=false; btn.textContent='Delete';} }
}
let VARIATIONS={hooks:[],image_scenes:[]};
async function loadVariations(){ try{ VARIATIONS=await api('/api/variations'); }catch(_){ } return VARIATIONS; }
function parseLines(v){ return String(v||'').split(/\n+/).map(s=>s.trim()).filter(Boolean); }
function listToLines(v){ return Array.isArray(v)?v.join('\n'):''; }
function asList(v, json){ if(Array.isArray(v)) return v; try{ return JSON.parse(json||'[]')||[]; }catch(_){ return []; } }
function optHtml(list, selected){ const s=(selected||'').trim(); let h='<option value="">Random</option>'; for(const v of list||[]){ const vv=String(v); h+=`<option value="${esc(vv)}" ${vv===s?'selected':''}>${esc(vv)}</option>`; } if(s && !(list||[]).includes(s)){ h+=`<option value="${esc(s)}" selected>${esc(s)} (current)</option>`; } return h; }
async function addGlobalVar(kind){ const inp=document.getElementById(kind==='hooks'?'new-hook':'new-scene'); const v=(inp?.value||'').trim(); if(!v) return; await api('/api/variations/'+kind,{method:'POST',body:JSON.stringify({value:v})}); inp.value=''; await loadPrompts(); }
async function addPromptAngle(id){ const inp=document.getElementById('new-angle-'+id); const v=(inp?.value||'').trim(); if(!v) return; await api('/api/prompts/special/'+id+'/angles',{method:'POST',body:JSON.stringify({value:v})}); inp.value=''; await loadPrompts(); }
async function loadPrompts(){
  await loadVariations();
  const m=await api('/api/prompts/main'); document.getElementById('mainPrompt').value=m.main_prompt||'';
  const data=await api('/api/prompts/special');
  const rows=Array.isArray(data)?data:(data.prompts||[]);
  if(data && !Array.isArray(data)){ VARIATIONS={hooks:data.hooks||[], image_scenes:data.image_scenes||[]}; }
  const el=document.getElementById('prompts'); el.innerHTML='';
  const add=document.createElement('div'); add.className='card'; add.innerHTML=`<h3>Add prompt</h3>
    <div class="row"><input id="new-prompt-name" placeholder="Name" style="width:220px"><input id="new-prompt-key" placeholder="key" style="width:160px"><input id="new-prompt-order" placeholder="order" style="width:80px"></div>
    <textarea rows="4" id="new-prompt-text" placeholder="Prompt text"></textarea>
    <label>Angles (one per line, prompt-specific)<textarea rows="3" id="new-prompt-angles"></textarea></label>
    <details><summary>Global hooks/scenes</summary>
      <div class="row"><input id="new-hook" placeholder="Add global hook" style="width:420px"><button onclick="addGlobalVar('hooks')">Add hook</button></div>
      <div class="meta">${esc((VARIATIONS.hooks||[]).join(' | '))}</div>
      <div class="row" style="margin-top:10px"><input id="new-scene" placeholder="Add global image scene" style="width:420px"><button onclick="addGlobalVar('scenes')">Add scene</button></div>
      <div class="meta">${esc((VARIATIONS.image_scenes||[]).join(' | '))}</div>
    </details>
    <div class="actions"><button onclick="addPrompt()">Add prompt</button></div>`;
  el.appendChild(add);
  for(const p of rows){
    const angles=asList(p.angles,p.angles_json);
    const prev={a:document.getElementById('sel-angle-'+p.id)?.value||'',h:document.getElementById('sel-hook-'+p.id)?.value||'',s:document.getElementById('sel-scene-'+p.id)?.value||''};
    const d=document.createElement('div'); d.className='card';
    d.innerHTML=`<h3>#${p.id} <input id="pn-${p.id}" value="${esc(p.name)}"> <small>${esc(p.prompt_key||'')}</small></h3>
      <label><input type="checkbox" id="pa-${p.id}" ${p.active?'checked':''}> active</label>
      <label>order <input id="po-${p.id}" value="${p.sort_order}" style="width:70px"></label>
      <textarea rows="5" id="pt-${p.id}">${esc(p.prompt_text||'')}</textarea>
      <div class="row"><label>Angle <select id="sel-angle-${p.id}">${optHtml(angles,prev.a)}</select></label><label>Hook <select id="sel-hook-${p.id}">${optHtml(VARIATIONS.hooks||[],prev.h)}</select></label><label>Scene <select id="sel-scene-${p.id}">${optHtml(VARIATIONS.image_scenes||[],prev.s)}</select></label></div>
      <div class="row"><input id="new-angle-${p.id}" placeholder="Add angle to this prompt" style="width:420px"><button onclick="addPromptAngle(${p.id})">Add angle</button></div>
      <details><summary>Angles for this prompt</summary><div class="meta">${esc(angles.join(' | ')||'No angles')}</div></details>
      <div class="actions"><button id="save-prompt-${p.id}" onclick="savePrompt(${p.id})">Save</button><button id="gen-prompt-${p.id}" onclick="generateFromPrompt(${p.id})">Generate draft</button><button id="del-prompt-${p.id}" class="danger" onclick="deletePrompt(${p.id})">Delete</button></div>
      <div class="action-status" id="prompt-status-${p.id}"></div>`;
    el.appendChild(d);
  }
}
async function savePrompt(id){
  const btn=document.getElementById('save-prompt-'+id), old=btn?.textContent; if(btn){btn.disabled=true; btn.textContent='Saving…';}
  try{
    await api('/api/prompts/special',{method:'PUT',body:JSON.stringify({id,name:document.getElementById('pn-'+id).value,prompt_text:document.getElementById('pt-'+id).value,active:document.getElementById('pa-'+id).checked,sort_order:parseInt(document.getElementById('po-'+id).value||'0',10)})});
    if(btn){btn.textContent='Saved'; setTimeout(()=>{btn.textContent=old; btn.disabled=false;},1200);} await loadPrompts();
  }catch(e){ if(btn){btn.disabled=false; btn.textContent=old;} alert('Save failed: '+e.message); }
}
async function addPrompt(){
  const body={name:document.getElementById('new-prompt-name').value,prompt_key:document.getElementById('new-prompt-key').value,prompt_text:document.getElementById('new-prompt-text').value,sort_order:parseInt(document.getElementById('new-prompt-order').value||'0',10),active:true,angles:parseLines(document.getElementById('new-prompt-angles').value)};
  await api('/api/prompts/special',{method:'POST',body:JSON.stringify(body)});
  await loadPrompts();
}
async function generateFromPrompt(id){
  const btn=document.getElementById('gen-prompt-'+id); const old=btn?.textContent; if(btn){btn.disabled=true; btn.textContent='Generating…';}
  const st=document.getElementById('prompt-status-'+id); if(st){st.className='action-status'; st.textContent='Generating draft…';}
  try{
    const body={angle:document.getElementById('sel-angle-'+id)?.value||'',hook:document.getElementById('sel-hook-'+id)?.value||'',image_scene:document.getElementById('sel-scene-'+id)?.value||''};
    await api('/api/prompts/special/'+id+'/generate',{method:'POST',body:JSON.stringify(body)});
    if(st){st.className='action-status ok'; st.textContent='Draft generated.';}
    setDraftView('unposted');
    await loadStatus(); tab('drafts'); await loadDrafts();
  }catch(e){ if(st){st.className='action-status err'; st.textContent='Generate failed: '+e.message;} alert('Generate failed: '+e.message); }
  finally{ if(btn){btn.disabled=false; btn.textContent=old;} }
}
async function deletePrompt(id){
  const ok=window.confirm(`Delete prompt #${id}? This cannot be undone.`);
  if(!ok){
    const btn=document.getElementById('del-prompt-'+id);
    if(btn && btn.dataset.armed!=='1'){btn.dataset.armed='1'; btn.textContent='Click again to delete'; setTimeout(()=>{btn.dataset.armed='0'; btn.textContent='Delete';},3000); return;}
    if(!btn || btn.dataset.armed!=='1') return;
  }
  const btn=document.getElementById('del-prompt-'+id); if(btn){btn.disabled=true; btn.textContent='Deleting…';}
  try{ await api('/api/prompts/special/'+id+'/delete',{method:'POST'}); await loadPrompts(); await loadStatus(); }
  catch(e){ alert('Delete failed: '+e.message); if(btn){btn.disabled=false; btn.textContent='Delete';} }
}
async function loadSchedule(){ const s=await api('/api/schedule'); document.getElementById('scheduleOut').textContent=JSON.stringify(s,null,2); if(s.slots&&s.slots[0]){document.getElementById('tz').value=s.slots[0].tz||'Africa/Algiers'; document.getElementById('times').value=s.slots.map(x=>x.local_time).join(',');} }
async function loadStats(){ document.getElementById('statsOut').textContent=JSON.stringify(await api('/api/stats?limit=100'),null,2); }

document.querySelectorAll('nav button').forEach(b=>b.onclick=()=>tab(b.dataset.tab));
document.getElementById('refreshDrafts').onclick=loadDrafts;
document.getElementById('viewUnposted').onclick=()=>{ setDraftView('unposted'); loadDrafts(); };
document.getElementById('viewPosted').onclick=()=>{ setDraftView('posted'); loadDrafts(); };
document.getElementById('draftFilter').onchange=()=>{ if(draftView==='unposted') loadDrafts(); };
document.getElementById('generateDraft').onclick=async(e)=>{
  const btn=e.target, old=btn.textContent; btn.disabled=true; btn.textContent='Generating…';
  const status=document.getElementById('status'); const sold=status.textContent; status.textContent='Generating draft… this can take a minute.';
  try{
    await api('/api/drafts',{method:'POST',body:JSON.stringify({count:1})});
    status.textContent='Draft generated.';
    setDraftView('unposted');
    await loadDrafts(); await loadStatus();
  }catch(err){ status.textContent=sold; alert('Generate failed: '+err.message); }
  finally{ btn.disabled=false; btn.textContent=old; }
};
document.getElementById('saveMainPrompt').onclick=async()=>{await api('/api/prompts/main',{method:'PUT',body:JSON.stringify({main_prompt:document.getElementById('mainPrompt').value})}); alert('saved');};
document.getElementById('saveSchedule').onclick=async()=>{const tz=document.getElementById('tz').value; const times=document.getElementById('times').value.split(',').map(s=>s.trim()).filter(Boolean); const r=await api('/api/schedule',{method:'POST',body:JSON.stringify({tz,times,post:true})}); document.getElementById('scheduleOut').textContent=JSON.stringify(r,null,2);};
document.getElementById('refreshStats').onclick=loadStats;
document.addEventListener('click',(e)=>{
  const a=e.target.closest('a[data-external="1"]');
  if(!a) return;
  e.preventDefault();
  void openExternal(a.href);
});
let lastLogTail='';
async function pollLogs(){
  try{
    const d=await api('/api/logs');
    const lines=(d && d.lines)||[];
    const el=document.getElementById('logOut');
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
    el.textContent=lines.join('\n');
    if(atBottom) el.scrollTop=el.scrollHeight;
    const tail=lines.length?lines[lines.length-1]:'';
    const busy=/still running|: starting|generating|waiting for lock|posting to Facebook|checking due drafts|overlaying logo/.test(tail);
    const state=document.getElementById('logState');
    state.textContent=busy?'Working…':'Process log';
    state.className='log-state'+(busy?' busy':'');
    const panel=document.getElementById('logPanel');
    if(busy && tail!==lastLogTail && !panel.open) panel.open=true;
    lastLogTail=tail;
  }catch(_){}
}
document.getElementById('killChatGPT').onclick=async(e)=>{
  const btn=e.target, old=btn.textContent;
  if(btn.disabled) return;
  btn.disabled=true; btn.textContent='Killing…';
  try{
    const r=await api('/api/chatgpt/kill',{method:'POST'});
    const status=document.getElementById('status');
    if(status) status.textContent=r&&r.killed?'Killed the running ChatGPT task.':'No ChatGPT task was running.';
  }catch(err){ alert('Kill failed: '+err.message); }
  finally{ setTimeout(()=>{btn.disabled=false; btn.textContent=old;},1200); }
};
setDraftView('unposted');
loadStatus(); loadDrafts();
pollLogs(); setInterval(pollLogs, 1500);
