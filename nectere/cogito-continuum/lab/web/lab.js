import {signal} from './signal.js'
import {SpeechPCM,pcm16} from './pcm.js'
import {atEndpoint,prepareCapture,recordMicrophone} from './capture.js'
import {playReplies} from './replies.js'
import {clipLibrary} from './clips.js'
import {exchangeLines,journals,responses,showReason,showRound} from './memories.js'

const $=id=>document.getElementById(id)
// Fari exposes these two CSS properties as tokens until faric supports them directly.
$('visual').style.maskImage='var(--mask-image)'
for(const id of ['words','hint','privacy']) $(id).style.textWrap='var(--text-wrap, wrap)'
const wave=signal($('visual'))
// Let longer controls wrap above the two-column phone breakpoint.
$('options').style.flexWrap='wrap'
const minds=[], cards={}
const emptyCounts=()=>Object.fromEntries(minds.map(id=>[id,0]))
const selection=ids=>ids.length>3?ids.length+' minds':ids.map(label).join(' & ')
const label=id=>id[0].toUpperCase()+id.slice(1)
const now=()=>performance.now()
const ms=value=>Number.isFinite(value)?Math.round(value)+' ms':'—'
const formatUs=v=>v<1000?v+' µs':(v/1000).toFixed(1)+' ms'
const op={save:'Remembered',known:'Already known',where:'Located',what:'Recall',who:'Recall',history:'History',confirm:'Save?',why:'Source',cancel:'Skipped',unknown:'Uncertain',imagine:'What if',clarify:'Clarify',undo:'Undone',decline:'Declined',recap:'Recall'}
const icon=name=>{
 const svg=document.createElementNS('http://www.w3.org/2000/svg','svg')
 const use=document.createElementNS(svg.namespaceURI,'use')
 use.setAttribute('href','#'+name);svg.append(use);return svg
}
const element=(tag,text='',cls='')=>{
 const n=document.createElement(tag);n.textContent=text;n.className=cls;return n
}
function hint(text,warn=false){$('hint').textContent=text;$('hint').classList.toggle('warn',warn)}
const welcome=$('hint').textContent
const reviewPrompt='Say “yes” to save or “no” to skip.'
const routeLabel={assistant:'Local language model',local:'Small learned model'}
function replyHint(turn,replies){
 if(replies.some(r=>r.op==='confirm'))return reviewPrompt
 if(replies.some(r=>r.learned&&r.op==='where'))return 'I understood a location question. Try asking “How do you know?”'
 if(replies.some(r=>r.learned&&r.op==='unknown'))return 'I heard a location question. Tell me where you last saw the item.'
 return (turn.recognizer||'Final')+' · '+turn.revisions.length+' transcript '+(turn.revisions.length===1?'version':'versions')+' · response times per mind'
}
const initial=$('words').cloneNode(true)
function caption(text){
 if(!text){$('words').replaceWith(initial.cloneNode(true));return}
 $('words').className=text.length>92?'live long':'live'
 $('words').textContent=text.length>180?'…'+text.slice(-179):text
}
async function request(path,room,body,headers={},signal){
 const response=await fetch('./'+path,{method:'POST',headers:{'X-Continuum':'1','X-Room':room||'',...headers},body,signal,keepalive:path==='close'})
 if(!response.ok)throw Error((await response.text()).trim().slice(0,165))
 return path==='speak'||path==='clips/audio'?response.arrayBuffer():response.json()
}
const library=clipLibrary(request,download)
async function openLab(experiment=false){
 const {room,model,recognizer,provider,minds:roster}=await request('open',null,null,experiment?{'X-Experiment':'memories'}:{})
 if(!minds.length){
  minds.push(...roster.split(','))
  $('reader').replaceChildren(...minds.map(id=>new Option(label(id),id)))
  $('reader').value='lumen'
  buildCards()
 }
 $('model').textContent=model.slice(0,8)
 const counts=experiment?Object.fromEntries(minds.map(id=>[id,100])):emptyCounts()
 return {room,model,recognizer,provider,experiment,clips:new Map(),selected:[...minds],counts,turns:[]}
}
let personal,lab,example,experiment,ctx,ready=false,task=null,lastSample=null
function prepareAudio(){
 if(!ctx||ctx.state==='closed'){
  ctx=new AudioContext({latencyHint:'interactive'})
  prepareCapture(ctx)
 }
}
function controls(){
 const active=Boolean(task)
 library.setBusy(active)
 $('actions').hidden=false
 const memory=!!lab?.experiment
 $('example').hidden=$('chain').hidden=$('memories').hidden=active||memory
 $('create').hidden=active
 $('memoryLab').hidden=!memory
 $('browseMemories').hidden=!memory||active
 for(const n of document.querySelectorAll('#memoryLab button,#askText,#round button,#memories'))n.disabled=active||!ready
 $('interrupt').hidden=task?.phase!=='record'
 $('talk').disabled=!ready
 for(const id of ['review','recognition','example','chain','create','reset','generate','filebtn'])$(id).disabled=active||!ready
 $('return').hidden=lab===personal||active||!lab
 $('wav').disabled=!lastSample
 $('studio').hidden=active||$('create').getAttribute('aria-pressed')!=='true'
 const action=task?.phase==='record'?'Finish turn':active?'Stop':'Start talking'
 $('talk').replaceChildren(icon(active?'stop':'mic'),action)
 $('talk').classList.toggle('active',active)
 for(const id of minds){
  cards[id].select.disabled=active
  cards[id].play.disabled=active||!cards[id].response
 }
}
function choose(targets){
 for(const id of minds){
  const c=cards[id],on=targets.includes(id)
  c.container.classList.toggle('unselected',!on)
  c.select.setAttribute('aria-pressed',String(on))
  c.count.textContent=lab.counts[id]+' '+(lab.counts[id]===1?'fact':'facts')
 }
}
function prepare(targets){
 choose(targets)
 showRound(null)
 for(const id of minds){
  const c=cards[id],on=targets.includes(id)
  c.response=null;c.play.disabled=true
  c.reason.hidden=true
  c.container.classList.remove('reacting')
  c.text.classList.add('waiting')
  c.text.textContent=on?(task?'Listening…':lab.experiment?'Ready for a question':'Waiting for speech'):'Sitting this turn out'
  c.tag.textContent=on?'Ready':'Paused';c.cost.textContent='';c.cost.title=''
 }
}
function show(reactions,final){
 for(const r of reactions||[]){
  const c=cards[r.mind]
  c.text.textContent=r.answer
  c.text.classList.remove('waiting')
  c.tag.textContent=final?(op[r.op]||label(r.op)):r.op==='unknown'?'Listening':'Tentative'
  showReason(c,r)
  c.cost.textContent=formatUs(r.us)
  c.cost.title='Interpretation and memory time'+(r.score?' · intent score '+Math.round(100*r.score)+'%':'')
  c.container.classList.toggle('reacting',!final)
  if(final){
   lab.counts[r.mind]=r.count
   c.count.textContent=r.count+' '+(r.count===1?'fact':'facts')
   c.response=r;c.play.disabled=!!task
  }
 }
}
function buildCards(){
 for(const id of minds){
  const container=element('article','',id),head=element('div','','head'),select=element('button')
  const name=element('div'),count=element('small','0 facts')
  name.append(element('strong',label(id)),count)
  const planet=element('span','','planet')
  const index=minds.indexOf(id)
  if(index>=3)planet.style.filter='hue-rotate('+(index*137%360)+'deg)'
  select.append(planet,name,icon('check'))
  select.setAttribute('aria-label','Include '+label(id))
  select.setAttribute('aria-pressed','true')
  select.onclick=()=>{
   if(!lab||task)return
   const chosen=lab.selected
   if(chosen.length===1&&chosen[0]===id){hint('Select another mind before pausing the last one.',true);return}
   lab.selected=minds.filter(m=>m===id?!chosen.includes(m):chosen.includes(m))
   prepare(lab.selected);caption('')
   $('timing').hidden=true
   $('words').querySelector('em').textContent=selection(lab.selected)
   hint(selection(lab.selected)+' selected for the next turn.')
  }
  head.append(select)
  const text=element('div','Waiting for speech','answer waiting')
  const sub=element('div','','sub'),tag=element('b','Ready'),cost=element('code')
  const play=element('button');play.append(icon('voiceIcon'));play.setAttribute('aria-label','Hear '+label(id))
  play.onclick=()=>run(async job=>{await replyVoice(job,[cards[id].response]);hint('Played '+label(id)+'’s last answer.')})
  sub.append(tag,cost,play)
  const reason=element('div','','reason');reason.hidden=true
  container.append(head,text,reason,sub)
  $('cards').append(container)
  cards[id]={container,count,text,tag,cost,select,play,reason}
 }
}
function timings(turn){
 $('timing').hidden=false
 $('first').textContent=ms(turn.firstWords)
 $('idea').textContent=ms(turn.firstMeaning)
 $('delayMs').textContent=ms(turn.finalDelay)
 $('soundMs').textContent=ms(turn.voiceDelay)
}
function renderLog(){
 $('history').hidden=!lab.turns.length
 $('rows').replaceChildren()
 for(const turn of lab.turns.slice(-40).reverse()){
  const row=element('details')
  const summary=element('summary',turn.text)
  summary.append(element('span',selection(turn.targets)+' · '+(turn.source==='Typed'?'Typed':ms(turn.finalDelay))))
  const list=element('ol')
  for(const rev of turn.revisions){
   const item=element('li')
   item.append(element('code','+'+ms(rev.at)),(rev.final?'Final · ':'')+rev.text)
   for(const r of rev.reactions){
    const route=routeLabel[r.route]||(r.learned?'Learned parser':'')
    item.append(element('small',[label(r.mind),route,r.answer,formatUs(r.us)].filter(Boolean).join(' · ')))
    if(r.exchange)item.append(element('small','After discussion · '+r.exchange.answer+' '+r.exchange.why))
   }
   list.append(item)
  }
  row.append(summary,list);$('rows').append(row)
 }
}
function restore(){
 prepare(lab.selected)
 const latest=lab.turns.at(-1)
 caption(latest?.text)
 if(!latest)$('words').querySelector('em').textContent=selection(lab.selected)
 $('timing').hidden=true
 if(latest){
  if(latest.source!=='Typed')timings(latest)
  show(responses(latest),true);showRound(latest)
 }
 $('listeners').textContent=lab.experiment?'Memory experiment':lab===example?lab.title:'Listening panel'
 renderLog();controls()
}
function cancel(){
 const job=task
 if(!job)return
 job.cancelled=true
 job.controller.abort()
 job.player?.stop()
 job.bail?.(new Error('Cancelled'))
}
function check(job){if(job.cancelled)throw Error('Cancelled')}
async function run(fn){
 if(task||!ready)return
 const job=task={phase:'starting',controller:new AbortController(),fast:new Map(),pending:new Map()}
 controls()
 try{
  // Let the browser choose the hardware clock. Both input paths resample
  // explicitly. Microphone access and context resume share the same tap.
  prepareAudio()
  if(fn!==microphone)await ctx.resume()
  check(job);await fn(job)
 }catch(err){
  if(job.cancelled)hint('Stopped. Only completed turns stay in the log.')
  else if(err.name==='NotAllowedError')hint('Allow microphone access in this browser or try Run example.',true)
  else if(err.name==='NotFoundError')hint('No microphone found. Make audio or run the example instead.',true)
  else hint(err.message||'Audio unavailable. Try again.',true)
 }finally{
  if(job.stream)await request('cancel',job.room,null,{'X-Stream':job.stream}).catch(()=>{})
  task=null;wave.idle();restore()
 }
}
async function speak(text,mind,natural,saveInput=false,signal){
 const trimmed=Array.from(text).slice(0,300).join('')
 const bytes=await request('speak',lab.room,JSON.stringify({text:trimmed,mind,natural}),{'Content-Type':'application/json'},signal)
 if(saveInput)lastSample=new Blob([bytes],{type:'audio/wav'})
 return ctx.decodeAudioData(bytes)
}
// Only exact matches can play. Share in-flight work between tentative and
// final responses. Keep natural clips per room and fast clips per job.
const voiceKey=r=>r.mind+'\n'+r.answer
function voiceBuffer(job,r,natural){
 const clips=natural?lab.clips:job.fast,key=voiceKey(r),id=natural+'\n'+key
 if(clips.has(key))return clips.get(key)
 if(job.pending.has(id))return job.pending.get(id)
 const render=speak(r.answer,r.mind,natural,false,job.controller.signal).then(buffer=>{
  check(job)
  if(clips.size>=2*minds.length)clips.delete(clips.keys().next().value)
  clips.set(key,buffer)
  return buffer
 }).finally(()=>job.pending.delete(id))
 job.pending.set(id,render)
 return render
}
// Limit speculation to one request per worker. Replace obsolete queued
// predictions, leaving browser connections free for the microphone.
async function prepareVoices(job,replies,natural){
 const queue=natural?'neuralQueue':'fastQueue'
 const busy=Boolean(job[queue])
 job[queue]=[...replies]
 if(busy)return
 try{
  while(job[queue].length&&task===job&&!job.cancelled){
   const r=job[queue].shift()
   if(!natural&&lab.clips.has(voiceKey(r))&&$('voice').value==='auto')continue
   await voiceBuffer(job,r,natural)
  }
 }catch{}finally{job[queue]=null}
}
function playback(job,audio,offset=0){
 const player=ctx.createBufferSource()
 player.buffer=audio;player.connect(ctx.destination);job.player=player
 const end=new Promise(resolve=>{player.onended=()=>{if(job.player===player)job.player=null;resolve()}})
 player.start(0,offset)
 return end
}
async function replyVoice(job,replies,turn,next){
 if(!replies.length)return
 job.phase='playback';controls()
 hint(replies.length>1?replies.length+' minds are answering together…':label(replies[0].mind)+' is answering…')
 const mode=$('voice').value
 const neural=replies.map(r=>mode==='natural'||(mode==='auto'&&lab.clips.has(voiceKey(r))))
 const buffers=await Promise.all(replies.map((r,i)=>voiceBuffer(job,r,neural[i])))
 check(job)
 const player=job.player=playReplies(ctx,buffers)
 if(turn&&turn.voiceDelay==null){
  turn.firstVoice=neural.every(Boolean)?'natural':neural.some(Boolean)?'mixed':'fast'
  turn.voiceDelay=Math.round(now()-job.started-turn.speechEnd+player.delay)
  timings(turn)
 }
 if(mode!=='fast')prepareVoices(job,next?[next]:replies,true)
 for(const r of replies)cards[r.mind].container.classList.add('speaking')
 try{await player.done}finally{
  job.player=null
  for(const r of replies)cards[r.mind].container.classList.remove('speaking')
 }
 check(job)
}

// Serialize packets to preserve the recognizer's sample order. A complete
// hypothesis replaces the preceding one. Only /finish can change a graph.
async function startTurn(job,targets,source){
 job.room=lab.room;job.phase='starting'
 prepare(targets);controls();caption('Listening…');hint(source)
 $('timing').hidden=true
 const headers={'X-Targets':targets.join(',')}
 if(source==='Microphone'){
  headers['X-Input']='microphone'
  headers['X-Recognition']=$('recognition').value
  if($('review').checked)headers['X-Review']='1'
  if(library.saving())headers['X-Save-Clip']='1'
 }
 const {stream}=await request('start',job.room,null,headers)
 job.stream=stream;check(job)
 if(source!=='Microphone')job.started=now()
 const turn={source,targets:[...targets],recordedAt:new Date().toISOString(),revisions:[],packets:[],pauseMs:Number($('delay').value)}
 if(source==='Microphone'){
  turn.review=headers['X-Review']==='1'
  turn.inputDelay=job.inputDelay
 }
 let seq=0,previous='',chain=Promise.resolve(),failed=null,prepared=false
 async function send(data,final){
  check(job)
  if(failed)throw failed
  const sent=now()
  const p=await request(final?'finish':'chunk',job.room,data,{'X-Stream':stream,'X-Sequence':String(seq++)},job.controller.signal)
  const at=Math.round(now()-job.started)
  if(final)job.stream=null
  check(job)
  if(p.clipStatus)library.status(p.clipStatus)
  if(p.voiced)turn.speechEnd=(turn.inputDelay||0)+Math.max(0,p.audioMs-p.quiet)
  turn.packets.push({at,rtt:Math.round(now()-sent),audioMs:p.audioMs,recognitionUs:p.recognitionUs,quiet:p.quiet,final})
  if(p.transcript!==previous||final){
   previous=p.transcript
   if(!p.transcript){if(final)throw Error('No speech detected. Check the microphone or try a different clip.');caption('Listening…');prepare(targets);return}
   turn.firstWords??=at
   if(p.reactions?.some(r=>!['unknown','clarify'].includes(r.op)))turn.firstMeaning??=at
   turn.revisions.push({at,text:p.transcript,final,panelUs:p.panelUs,reactions:p.reactions||[]})
   caption(p.transcript);show(p.reactions,final)
   if(!final&&p.reactions?.length&&$('voice').value!=='fast'&&$('speaker').value!=='off'){
    const likely=p.reactions.filter(r=>r.op!=='unknown')
    prepareVoices(job,$('speaker').value==='together'?likely:likely.slice(0,1),true)
   }
   if(!final)hint('Tentative · '+source+' · '+targets.length+' listening')
   if(final){
    turn.recognizer=p.recognizer;turn.language=p.language
    turn.text=p.transcript;turn.finalDelay=Math.round(at-turn.speechEnd)
    lab.turns.push(turn);timings(turn);renderLog();showRound(turn)
   }
  }
  // At most one set of fallback clips during the closing pause. Generating
  // twelve clips for every partial word competes with microphone packets.
  if(!final&&!prepared&&p.transcript&&job.phase==='record'&&turn.pauseMs&&
     p.quiet>=Math.max(320,turn.pauseMs-480)&&p.quiet<turn.pauseMs&&
     $('speaker').value==='together'&&$('voice').value!=='natural'){
   prepared=true
   prepareVoices(job,turn.revisions.at(-1).reactions,false)
  }
  if(!final&&job.phase==='record'&&atEndpoint(p,turn.pauseMs,job.capturedMs))job.finish()
 }
 // Send each 80 ms packet immediately when possible. If a request is still
 // in flight, batch only unsent audio. Drain every captured frame before
 // finalization, including speech that arrived after an older VAD decision.
 const batchLimit=16*960
 let queued=null
 return {
  push(data){
   if(failed)return
   if(queued&&queued.length+data.length<=batchLimit){
    queued.parts.push(data);queued.length+=data.length
    return
   }
   const block=queued={parts:[data],length:data.length}
   chain=chain.then(()=>{
    if(queued===block)queued=null
    if(block.parts.length===1)return send(data,false)
    const joined=new Int16Array(block.length)
    let offset=0
    for(const part of block.parts){joined.set(part,offset);offset+=part.length}
    return send(joined,false)
   }).catch(e=>{failed??=e;job.bail?.(e)})
  },
  async end(){
   await chain
   check(job)
   await send(new Int16Array(),true)
   check(job)
   return turn
  }
 }
}
async function answer(job,turn,mode){
 wave.idle()
 const replies=responses(turn)
 const timing=turn.source==='Typed'||turn.discussed||job.replay?null:turn
 if(mode==='together')await replyVoice(job,replies,timing)
 if(mode==='first')await replyVoice(job,replies.slice(0,1),timing)
 if(mode==='all')for(const [i,r] of replies.entries())await replyVoice(job,[r],timing,replies[i+1])
 if(replies.some(r=>r.exchange))hint(turn.discussed?'Compare each reply with the original answer below.':'Independent answers ready. Choose “Let them discuss” to compare.')
 else hint(replyHint(turn,replies))
}

async function microphone(job){
 do{
  check(job);job.phase='starting'
  job.started=now()
  controls();hint('Opening microphone…')
  const recording=recordMicrophone(ctx,()=>{
   job.inputDelay=Math.max(0,Math.round(now()-job.started)-20)
   const opening=startTurn(job,lab.selected,'Microphone')
   job.phase='record';controls()
   const pending=lab.turns.at(-1)?.revisions.at(-1).reactions.some(r=>r.op==='confirm'&&lab.selected.includes(r.mind))
   if(pending)hint('Listening · '+reviewPrompt)
   else hint(Number($('delay').value)?'Listening · pause to send or press Finish turn':'Listening · press Finish turn to send')
   return opening
  },(frame,elapsed,signal)=>{
   job.capturedMs=elapsed
   wave.feed(frame)
   if(elapsed===3000&&!signal)hint('No microphone signal yet. Check your input or unmute it.',true)
  })
  job.bail=recording.cancel
  job.finish=()=>{
   if(job.phase!=='record')return
   job.phase='ending';controls();recording.finish()
  }
  let out
  try{out=await recording.done}finally{job.bail=job.finish=null}
  check(job)
  job.phase='ending';controls();hint('Transcribing the full sentence…')
  const turn=await out.end()
  await answer(job,turn,$('speaker').value)
 }while($('auto').checked&&!job.cancelled)
}

// All generated, uploaded and demo audio is clocked at its actual duration.
// Even the last word goes through recognition. No input text goes to React.
async function clip(job,buffer,targets,source,mode){
 check(job)
 if(buffer.duration>59||buffer.duration<.1)throw Error('Choose a clip between 0.1 and 59 seconds.')
 const out=await startTurn(job,targets,source)
 const length=Math.ceil(buffer.length*16000/buffer.sampleRate)
 const pcm=new Int16Array(Math.ceil(length/1280)*1280)
 let pos=0
 const mono=new Float32Array(buffer.length)
 for(let ch=0;ch<buffer.numberOfChannels;ch++){
  const samples=buffer.getChannelData(ch)
  for(let i=0;i<samples.length;i++)mono[i]+=samples[i]/buffer.numberOfChannels
 }
 new SpeechPCM(buffer.sampleRate,v=>{pcm[pos++]=pcm16(v)}).push(mono)
 job.phase='playing';controls()
 const done=playback(job,buffer)
 job.started=now()
 for(let i=0;i<pcm.length;i+=1280){
  await new Promise(r=>setTimeout(r,Math.max(0,job.started+(i+1280)/16-now())))
  check(job)
  const chunk=pcm.slice(i,i+1280)
  for(let n=0;n<1280;n+=320)wave.feed(chunk.subarray(n,n+320))
  out.push(chunk)
 }
 await done
 const turn=await out.end()
 await answer(job,turn,mode)
}
async function demo(job,chain=false){
 hint('Preparing the three-turn example…')
 if(!example)example=await openLab()
 else{await request('reset',example.room);example.turns=[];example.clips=new Map();example.counts=emptyCounts()}
 example.title=chain?'Follow the keys':'Example panel'
 example.selected=[...minds]
 check(job);lab=example;restore()
 const steps=chain?[
  ['sample0',['atlas','lumen'],'Atlas and Lumen hear where the keys are'],
  ['car',['atlas'],'Only Atlas hears where the bag is']
 ]:[
  ['sample0',['atlas'],'Only Atlas hears this fact'],
  ['sample1',['lumen'],'Only Lumen hears this fact']
 ]
 steps.push(['sample2',minds,'All listeners hear the same question'])
 for(const [i,[file,targets,title]] of steps.entries()){
  const response=await fetch('./'+file+'.wav')
  if(!response.ok)throw Error('Example audio unavailable. Please try again.')
  const buf=await ctx.decodeAudioData(await response.arrayBuffer())
  const last=i===steps.length-1
  const mode=last?$('speaker').value:'off'
  await clip(job,buf,targets,(i+1)+' of '+steps.length+' · '+title,mode)
  if(!last)await new Promise(r=>setTimeout(r,490))
  check(job)
 }
 hint(chain?'Atlas heard both clues. Lumen heard one. Nova heard only the question. Try “How do you know?”':'Same question, different memories. Nova never heard either fact.')
}
// A long press starts a turn. Consume its click so releasing the button
// cannot immediately finish the same turn.
let pressed=false
$('talk').onpointerdown=e=>{
 if(!e.isPrimary||e.button!==0)return
 pressed=!task&&ready
 if(pressed)run(microphone)
}
$('talk').onpointercancel=()=>{
 if(pressed)cancel()
 pressed=false
}
$('talk').onkeydown=e=>{
 if(e.key!==' '&&e.key!=='Enter')return
 e.preventDefault()
 if(e.repeat)return
 pressed=false
 activateTalk()
}
function activateTalk(){
 if(task?.phase==='record')task.finish()
 else if(task)cancel()
 else run(microphone)
}
$('talk').onclick=e=>{
 if(pressed&&e.detail){
  pressed=false
  if(ctx?.state==='suspended')ctx.resume().catch(()=>{})
  return
 }
 pressed=false
 activateTalk()
}
$('interrupt').onclick=cancel
$('example').onclick=()=>run(demo)
$('chain').onclick=()=>run(job=>demo(job,true))
async function enterExperiment(){
 if(!experiment)experiment=await openLab(true)
 lab=experiment;restore()
 hint('12 separate journals · 100 starting facts each. Speak, type or pick a question.')
}
$('memories').onclick=()=>run(enterExperiment)
function ask(text){
 if(!text.trim())return
 $('askText').value=text
 run(async job=>{
  const targets=[...lab.selected],start=now()
  prepare(targets);caption(text);hint('Checking each journal…')
  const packet=await request('ask',lab.room,text,{'X-Targets':targets.join(',')},job.controller.signal)
  const turn={source:'Typed',targets,text:packet.transcript,recordedAt:new Date().toISOString(),
   revisions:[{at:Math.round(now()-start),text:packet.transcript,final:true,panelUs:packet.panelUs,reactions:packet.reactions}]}
  lab.turns.push(turn);restore()
  await answer(job,turn,$('speaker').value)
 })
}
$('askMemory').onsubmit=e=>{e.preventDefault();ask($('askText').value)}
for(const b of $('prompts').children)b.onclick=()=>ask(b.dataset.question)
journals(request,minds,()=>lab.room,ask)
$('hearExchange').onclick=()=>run(async job=>{
 const lines=exchangeLines(lab.turns.at(-1))
 for(const [i,r] of lines.entries())await replyVoice(job,[r],null,lines[i+1])
 hint('Played the exchange from this turn.')
})
for(const id of ['independent','discuss'])$(id).onclick=()=>run(async job=>{
 const turn=lab.turns.at(-1)
 turn.discussed=id==='discuss';job.replay=true
 restore();await answer(job,turn,$('speaker').value)
})
$('return').onclick=()=>{lab=personal;restore();hint('Back in your original test session.')}
$('create').onclick=()=>{
 const on=$('create').getAttribute('aria-pressed')!=='true'
 $('create').setAttribute('aria-pressed',String(on));controls()
 if(on){$('line').focus();hint('Synthesize a sentence or open an audio clip up to 59 seconds.')}
 else hint('Choose who listens and start talking.')
}
$('studio').onsubmit=e=>{
 e.preventDefault()
 const text=$('line').value.trim(),mind=$('reader').value
 if(text)run(async job=>{
  lastSample=null
  hint('Generating speech…')
  const buffer=await speak(text,mind,true,true)
  await clip(job,buffer,lab.selected,'Synthetic · '+label(mind),$('speaker').value)
 })
}
function download(blob,name){
 const url=URL.createObjectURL(blob)
 const a=element('a');a.href=url;a.download=name;a.click()
 setTimeout(()=>URL.revokeObjectURL(url),1000)
}
$('wav').onclick=()=>{if(lastSample)download(lastSample,'cogitamus-input-'+Date.now()+'.wav')}
$('filebtn').onclick=()=>$('file').click()
$('file').onchange=()=>{
 const file=$('file').files[0];$('file').value=''
 if(!file)return
 if(file.size>16*1024*1024){hint('Please choose a file smaller than 16 MB.',true);return}
 run(async job=>{
  const buffer=await ctx.decodeAudioData(await file.arrayBuffer())
  await clip(job,buffer,lab.selected,'Uploaded clip',$('speaker').value)
 })
}
const resetScope=$('resetScope').textContent
$('reset').onclick=()=>{
 $('resetScope').textContent=lab.experiment?'This restores the 12 starting journals and clears this experiment’s log. Your original session stays open.':resetScope
 $('clear').returnValue='';$('clear').showModal()
}
$('clear').onclose=async()=>{
 if($('clear').returnValue!=='reset'||task)return
 try{
  const counts=await request('reset',lab.room)
  lastSample=null;lab.clips=new Map();lab.counts=counts;lab.turns=[];lab.selected=[...minds];restore();hint(lab.experiment?'All 12 starting journals restored.':'Test memories cleared.')
 }catch(err){hint(err.message,true)}
}
$('export').onclick=()=>{
 const payload={model:lab.model,source:lab.experiment?'memories':lab===example?'example':'lab',timing:'Milliseconds from microphone activation, clip start or typed submission. Includes microphone startup in inputDelay. Delays from end of VAD speech, voice to scheduled onset. Worker times include interpretation and memory work in microseconds.',turns:lab.turns}
 download(new Blob([JSON.stringify(payload,null,2)],{type:'application/json'}),'cogitamus-'+Date.now()+'.json')
}
$('delay').onchange=()=>{if(!task)hint(Number($('delay').value)?'Microphone pause set to '+$('delay').value+' ms. A longer pause gives you more time to correct yourself.':'Press Finish turn when you’re done speaking. The one-minute limit still applies.')}
document.addEventListener('keydown',e=>{if(e.key==='Escape')cancel()})
document.addEventListener('visibilitychange',()=>{if(document.hidden)cancel()})
addEventListener('pagehide',event=>{
 cancel()
 if(!event.persisted)for(const room of [personal?.room,example?.room,experiment?.room])if(room)request('close',room).catch(()=>{})
})
function privacy(){
 const external=$('recognition').value==='api'
 $('privacy').textContent=external?
  'Microphone turns also go to '+personal.provider+' for transcription and may incur charges. Examples stay on the lab server.':
  (personal.recognizer==='Parakeet'?'Silero detects speech. Parakeet transcribes each turn. ':'')+'Audio stays on the lab server. Examples use synthetic speech.'
}
$('recognition').onchange=privacy
async function boot(){
 controls()
 // Only load code here. Permission and microphone input start on a press.
 try{prepareAudio()}catch{} // Some browsers require a user gesture.
 try{
  lab=personal=await openLab()
  $('recognition').value='local'
  $('providerChoice').hidden=!personal.provider
  privacy()
  while(true){
   const service=await (await fetch('./status')).json()
   if(service.ready){
    if(service.clips)await library.init()
    break
   }
   hint('Warming up the speech models…')
   await new Promise(r=>setTimeout(r,1400))
  }
  ready=true;$('local').textContent='Speech ready';$('local').classList.add('ready')
  hint(welcome)
  restore()
  if(new URLSearchParams(location.search).has('memories'))await enterExperiment()
 }catch(err){hint('Could not connect to the lab. Reload to try again.',true)}
}
boot()
