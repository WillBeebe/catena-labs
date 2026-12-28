// A turn carries one frozen independent pass and the matching peer responses.
// Switching views only selects what to render and play. It never resubmits a turn.
const $=id=>document.getElementById(id)
const label=id=>id[0].toUpperCase()+id.slice(1)
const actions={personal:'Personal',keep:'Kept',revise:'Revised',pushback:'Pushed back',lead:'Peer lead',connect:'Connected clues',unknown:'Unresolved'}

export function responses(turn){
 return turn.revisions.at(-1).reactions.map(r=>turn.discussed&&r.exchange?
  {...r,op:r.exchange.action,answer:r.exchange.answer,original:r.answer}:r)
}

// A short replay with the speakers whose evidence actually influenced
// this turn. Only use the original reports, question and recorded replies.
export function exchangeLines(turn){
 const replies=turn.revisions.at(-1).reactions
 const first=replies.find(r=>r.exchange?.action==='revise')||
  replies.find(r=>r.exchange?.action==='connect'&&!r.exchange.peer)||
  replies.find(r=>r.exchange?.peer)
 if(!first)return []
 const x=first.exchange
 const lines=[first]
 const advisor=replies.find(r=>r.mind===x.peer)
 if(advisor)lines.push(advisor)
 if(x.followup)lines.push({mind:first.mind,answer:x.followup})
 if(x.reply)lines.push({mind:x.replyBy,answer:x.reply})
 if(first.answer!==x.answer)lines.push({mind:first.mind,answer:x.answer})
 const dissent=replies.find(r=>r.exchange?.action==='pushback'&&r.mind!==first.mind&&r.mind!==advisor?.mind)
 if(dissent)lines.push({mind:dissent.mind,answer:dissent.exchange.why+' '+dissent.answer})
 return lines
}

export function showReason(card,r){
 const x=r.exchange
 card.reason.hidden=!r.original
 if(!r.original)return
 card.tag.textContent=actions[x.action]
 const details=[]
 if(r.original!==r.answer)details.push('Before · '+r.original)
 details.push(x.why)
 if(x.peer)details.push(label(x.peer)+' · '+x.hits+'/'+x.trials+' on practice questions')
 if(x.action==='revise'||x.action==='pushback')details.push('Disagreements · '+label(x.peer)+' '+(x.wins||0)+' · '+label(r.mind)+' '+(x.losses||0))
 if(x.followup)details.push(x.followup)
 if(x.reply)details.push(label(x.replyBy)+' · '+x.reply)
 card.reason.replaceChildren(...details.map(text=>{
  const n=document.createElement('small');n.textContent=text;return n
 }))
}

export function showRound(turn){
 const replies=turn?.revisions.at(-1).reactions
 const visible=replies?.some(r=>r.exchange)
 $('round').hidden=!visible
 if(!visible)return
 const discussed=!!turn.discussed
 $('hearExchange').hidden=!discussed||!exchangeLines(turn).length
 $('independent').setAttribute('aria-pressed',String(!discussed))
 $('discuss').setAttribute('aria-pressed',String(discussed))
 $('discuss').textContent=discussed?'After discussion':'Let them discuss'
 if(!discussed){
  const known=replies.filter(r=>r.op!=='unknown')
  const distinct=new Set(known.map(r=>r.answer)).size
  $('outcomes').textContent=known.length+' of '+replies.length+' answered · '+distinct+' distinct '+(distinct===1?'answer':'answers')
  $('exchange').textContent='Each listener used their own memories. Compare the same turn after they consult each other.'
  return
 }
 const counts=new Map()
 for(const {exchange:x} of replies)if(x)counts.set(x.action,(counts.get(x.action)||0)+1)
 $('outcomes').textContent=[...counts].map(([k,n])=>n+' '+(k==='lead'?'received a peer lead':actions[k].toLowerCase())).join(' · ')
 const r=replies.find(r=>r.exchange?.reply)||replies.find(r=>r.exchange?.peer)||replies.find(r=>r.exchange)
 const x=r.exchange
 const sample=x.reply?[label(r.mind)+' asked “'+x.followup+'”',label(x.replyBy)+' replied “'+x.reply+'”'].join(' '):x.why
 $('exchange').textContent=sample+' Practice scores are fictional. Discussion leaves every journal unchanged.'
}

export function journals(request,minds,room,ask){
 let rows=[],version=0
 const dialog=$('memoriesDialog'),select=$('journal'),search=$('findMemory')
 function draw(){
  const items=[],filter=search.value.trim().toLowerCase()
  for(const r of rows){
   if(!(r.text+' '+(r.question||'')).toLowerCase().includes(filter))continue
   const item=document.createElement('div')
   if(r.question){
    const button=document.createElement('button')
    button.textContent=r.question
    button.onclick=()=>{dialog.close();ask(r.question)}
    item.append(button)
   }
   if(r.earlier)item.className='earlier'
   item.append((r.earlier?'Earlier · ':'')+r.text)
   items.push(item)
  }
  const current=rows.filter(r=>!r.earlier).length
  $('memoryCount').textContent=current+' current facts · '+(rows.length-current)+' earlier records'+(filter?' · '+items.length+(items.length===1?' match':' matches'):'')
  $('memoryList').replaceChildren(...items)
  $('memoryList').scrollTop=0
 }
 async function load(){
  const key=++version
  $('memoryCount').textContent='Reading journal…'
  $('memoryList').replaceChildren()
  rows=[]
  try{
   const data=await request('memories',room(),null,{'X-Mind':select.value})
   if(key!==version)return
   rows=data;draw()
  }catch(err){if(key===version)$('memoryCount').textContent=err.message}
 }
 select.onchange=load
 search.oninput=draw
 $('closeMemories').onclick=()=>dialog.close()
 $('browseMemories').onclick=()=>{
  if(!select.options.length)select.replaceChildren(...minds.map(id=>new Option(label(id),id)))
  search.value='';dialog.showModal();load()
 }
}
