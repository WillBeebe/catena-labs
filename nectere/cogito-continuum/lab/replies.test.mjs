import assert from 'node:assert/strict'
import {test} from 'node:test'
import {playReplies} from './web/replies.js'

function audio(){
 const players=[],pans=[]
 const node=()=>({connect(){},disconnect(){}})
 const context={
  currentTime:12,
  destination:node(),
  createGain:()=>({...node(),gain:{}}),
  createDynamicsCompressor:()=>({...node(),threshold:{},knee:{},ratio:{},attack:{},release:{}}),
  createStereoPanner(){
   const pan={}
   pans.push(pan)
   return {...node(),pan}
  },
  createBufferSource(){
   const player={...node(),start(time,offset){this.time=time;this.offset=offset},stop(){this.stopped=true;this.onended()}}
   players.push(player)
   return player
  }
 }
 return {context,players,pans}
}

function clip(lead){
 const samples=new Float32Array(lead+80)
 samples[lead]=.25
 return {sampleRate:1000,getChannelData:()=>samples}
}

test('all selected voices line up despite different silence, and Stop stops the group',async()=>{
 const {context,players,pans}=audio()
 const leads=[45,0,27,200,3,52,1,190,113,6,78,19]
 const group=playReplies(context,leads.map(clip))
 assert.equal(players.length,12)
 for(const [i,p] of players.entries()){
  const audible=p.time+leads[i]/1000-p.offset
  assert.ok(Math.abs(audible-context.currentTime-group.delay/1000)<1e-6)
  assert.ok(p.time>=context.currentTime&&p.offset>=0)
 }
 assert.ok(pans[0].value<0&&pans.at(-1).value>0)
 group.stop()
 await group.done
 assert.ok(players.every(p=>p.stopped))
})

test('group finishes with the last voice and a solo reply can start immediately',async()=>{
 const {context,players}=audio()
 const group=playReplies(context,[clip(20),clip(50)])
 let done=false
 group.done.then(()=>{done=true})
 players[1].onended()
 await new Promise(resolve=>setImmediate(resolve))
 assert.equal(done,false)
 players[0].onended()
 await group.done
 assert.equal(done,true)
 const solo=playReplies(context,[clip(0)])
 assert.equal(players[2].time,context.currentTime)
 players[2].onended()
 await solo.done
})
