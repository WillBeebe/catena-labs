// The clip library is separate from the live conversation and its memories.
export function clipLibrary(request,download){
 const $=id=>document.getElementById(id)
 const dialog=$('clipDialog'),audio=$('clipAudio'),save=$('saveClips')
 const call=(path,data)=>request('clips'+path,null,data?JSON.stringify(data):null,{'Content-Type':'application/json'})
 const titles={pending:'Unlabeled',correct:'Confirmed',corrected:'Corrected',unusable:'Unclear'}
 let items=[],current=null,url=null,active=false,changing=false,enabled=false,loading=false
 function setBusy(busy){
  active=busy
  save.disabled=active||changing
  $('openClips').disabled=active||changing
 }
 function status(state){
  enabled=save.checked=state.enabled
  $('clipCount').textContent=state.pending+' flagged'
  $('clipCount').hidden=!state.pending
  $('clipState').textContent=state.saveFailed?'Could not save this clip.':
   (state.enabled?'Keeping the latest '+state.limit+' on this lab':'Saving paused')+' · '+state.total+' saved'
  $('clipDetails').textContent='Only the newest '+state.limit+' completed microphone turns stay on this lab host. Labels preserve the original transcript and leave memories unchanged.'
 }
 async function init(){
  $('clipTools').hidden=$('clipResetNote').hidden=false
  try{status(await call('/status'))}
  catch{
   enabled=save.checked=false
   $('clipState').textContent='Clip storage unavailable. Saving is off.'
  }
 }
 save.onchange=async()=>{
  changing=true
  setBusy(active)
  try{status(await call('/collection',{enabled:save.checked}))}
  catch{
   enabled=save.checked=false
   $('clipState').textContent='Saving off in this tab. Reload to check the lab setting.'
  }finally{changing=false;setBusy(active)}
 }
 function releaseAudio(){
  audio.pause()
  audio.removeAttribute('src')
  audio.load()
  if(url)URL.revokeObjectURL(url)
  url=null
 }
 function notice(message){$('clipNotice').textContent=message}
 function editor(){
  const text=$('clipLabel').value.trim()
  $('saveLabel').disabled=loading||!text||text===current?.transcript
  $('correctClip').disabled=loading||!current?.transcript
  $('unclearClip').disabled=$('deleteClip').disabled=loading||!current
  $('exportLabels').disabled=loading||!items.some(c=>c.status!=='pending')
  $('clearClips').disabled=loading||!items.length
  $('clipLabel').disabled=$('clipFilter').disabled=loading
 }
 $('clipLabel').oninput=editor
 async function select(c){
  releaseAudio()
  current=c
  $('clipEditor').hidden=!c
  for(const row of $('clipList').children)row.setAttribute('aria-pressed',String(row.dataset.id===c?.id))
  if(!c){editor();return}
  $('clipReason').textContent=c.reasons.join(' · ')||'No issue detected'
  $('clipHeard').textContent=c.transcript?'Heard “'+c.transcript+'”':'No final transcript'
  $('clipPreview').textContent=c.preview&&c.preview!==c.transcript?'Last preview “'+c.preview+'”':''
  if(c.firstPreview&&c.firstPreview!==c.preview&&c.firstPreview!==c.transcript){
   $('clipPreview').textContent=['First preview “'+c.firstPreview+'”',$('clipPreview').textContent].filter(Boolean).join(' · ')
  }
  $('clipLabel').value=c.label||c.transcript
  editor()
  try{
   const bytes=await call('/audio',{id:c.id})
   if(current!==c||!dialog.open)return
   url=URL.createObjectURL(new Blob([bytes],{type:'audio/wav'}))
   audio.src=url
  }catch(err){if(current===c)notice(err.message)}
 }
 function render(prefer){
  const filter=$('clipFilter').value
  const visible=items.filter(c=>filter==='all'||(filter==='flagged'?c.status==='pending'&&c.reasons.length:c.status!=='pending'))
  const list=$('clipList')
  list.replaceChildren()
  const count=s=>items.filter(c=>c.status===s).length
  $('clipStats').textContent=items.length+' saved · '+count('correct')+' confirmed · '+count('corrected')+' corrected · '+count('unusable')+' unclear'
  if(!visible.length)list.textContent=!items.length?'Your first saved microphone turn will appear here.':
    filter==='flagged'?'No flagged clips left. Choose All clips to check any turn.':'No labels yet.'
  for(const c of visible){
   const row=document.createElement('button')
   row.className='clipRow'
   row.dataset.id=c.id
   const meta=document.createElement('small'),title=document.createElement('span')
   const stamp=new Date(c.recordedAt).toLocaleString(undefined,{month:'short',day:'numeric',hour:'numeric',minute:'2-digit'})
   meta.textContent=stamp+' · '+(c.durationMs/1000).toFixed(1)+' s · '+(c.status==='pending'&&c.reasons.length?'Flagged':titles[c.status])
   title.textContent=c.label||c.transcript||'No words recognized'
   row.append(meta,title)
   row.onclick=()=>{if(!loading){notice('');select(c)}}
   list.append(row)
  }
  select(visible.find(c=>c.id===prefer)||visible[0])
 }
 async function refresh(path='',data,message=''){
  if(loading)return
  loading=true
  editor()
  notice(path?'Saving…':'Loading…')
  try{
   const result=await call(path,data)
   status(result)
   if(!dialog.open)return
   items=result.clips
   if(!path)$('clipFilter').value=result.pending?'flagged':'all'
   notice(message)
   render(data?.id)
  }catch(err){notice(err.message)}
  finally{loading=false;editor()}
 }
 $('openClips').onclick=()=>{
  dialog.showModal()
  refresh()
 }
 $('clipFilter').onchange=()=>{notice('');render()}
 $('closeClips').onclick=()=>dialog.close()
 dialog.onclose=()=>{
  current=null
  items=[]
  releaseAudio()
  $('clipList').replaceChildren()
  $('clipLabel').value=''
  $('clipEditor').hidden=true
 }
 addEventListener('pagehide',()=>{if(dialog.open)dialog.close()})
 function label(status){
  if(current)refresh('/label',{id:current.id,status,label:status==='corrected'?$('clipLabel').value.trim():''},'Label saved.')
 }
 $('saveLabel').onclick=()=>label('corrected')
 $('correctClip').onclick=()=>label('correct')
 $('unclearClip').onclick=()=>label('unusable')
 $('deleteClip').onclick=()=>{
  if(current&&confirm('Delete this recording and its label?'))refresh('/delete',{id:current.id},'Clip deleted.')
 }
 $('clearClips').onclick=()=>{
  if(confirm('Permanently delete all saved microphone clips and labels from this lab?'))refresh('/clear',{confirm:true},'Clips and labels deleted.')
 }
 $('exportLabels').onclick=()=>{
  const labels=items.filter(c=>c.status!=='pending')
  download(new Blob([JSON.stringify(labels,null,2)],{type:'application/json'}),'speech-labels.json')
 }
 return {init,status,setBusy,saving:()=>enabled&&save.checked&&!changing}
}
