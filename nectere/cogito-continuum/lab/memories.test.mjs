import assert from 'node:assert/strict'
import {test} from 'node:test'
import {exchangeLines,responses} from './web/memories.js'

test('the playback follows the actual dissent, witness and change without changing the original',()=>{
 const reactions=[
  {mind:'atlas',answer:'Dock',exchange:{action:'revise',answer:'Station',peer:'lyra',followup:'Any witnesses?',replyBy:'theo',reply:'Station confirmed'}},
  {mind:'lyra',answer:'Station',exchange:{action:'pushback',answer:'Station',peer:'sage'}},
  {mind:'sage',answer:'Dock',exchange:{action:'pushback',answer:'Dock',why:'I disagree.'}},
 ]
 const turn={revisions:[{reactions:[]},{reactions}]}
 const before=structuredClone(reactions)
 assert.deepEqual(responses(turn),before)
 turn.discussed=true
 assert.equal(responses(turn)[0].answer,'Station')
 assert.deepEqual(exchangeLines(turn).map(r=>[r.mind,r.answer]),[
  ['atlas','Dock'],['lyra','Station'],['atlas','Any witnesses?'],['theo','Station confirmed'],['atlas','Station'],['sage','I disagree. Dock']
 ])
 turn.discussed=false
 assert.deepEqual(responses(turn),before)
})

test('a personal observation does not produce a peer conversation',()=>{
 const r={mind:'atlas',answer:'Bag',exchange:{action:'personal',answer:'Bag'}}
 assert.deepEqual(exchangeLines({revisions:[{reactions:[r]}]}),[])
})
