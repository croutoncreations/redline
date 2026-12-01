const {test}=require('node:test');
const assert=require('node:assert/strict');
const reconcile=require('./reconcile.cjs');

function fixture(count=2) {
 const prs=Array.from({length:count},(_,i)=>({number:i+1,head:{sha:`head-${i+1}`},base:{sha:'base'}}));
 const calls=[],published=[],checks=[],errors=[];
 return {calls,published,checks,errors,args:{github:{paginate:async()=>prs,rest:{pulls:{list:()=>{}},checks:{create:async c=>checks.push(c)}}},context:{repo:{owner:'owner',repo:'repo'}},core:{info:()=>{},warning:()=>{},setFailed:e=>errors.push(e)},sleep:async()=>{},
 run:(_file,_args,options)=>{calls.push(options.env);return JSON.stringify({pr_number:Number(options.env.PR_NUMBER)})},publishReport:async args=>published.push(args.result.pr_number)}};
}

test('reconciliation evaluates only selected PRs with no repro or duplicate scan',async()=>{
 const f=fixture();await reconcile(f.args);
 assert.deepEqual(f.published,[1,2]);assert.equal(f.calls.length,2);
 for(const call of f.calls){assert.equal(call.REPRO_PASS,'');assert.equal(call.EXPECTED_BASE_SHA,'base')}
});

test('unsharded oversized sweep fails instead of omitting PRs',async()=>{
 const f=fixture(26);await assert.rejects(()=>reconcile(f.args),/shard/);
});

test('shards cover a large repository without truncation',async t=>{
 const old=process.env.RECONCILE_PR_NUMBERS;t.after(()=>{if(old===undefined)delete process.env.RECONCILE_PR_NUMBERS;else process.env.RECONCILE_PR_NUMBERS=old});
 const f=fixture(31);
 for(let i=1;i<=31;i+=5){process.env.RECONCILE_PR_NUMBERS=JSON.stringify(Array.from({length:Math.min(5,32-i)},(_,j)=>i+j));await reconcile(f.args)}
 assert.deepEqual(f.published,Array.from({length:31},(_,i)=>i+1));
 for(const value of ['[1,1]','[0]','["1"]','[1,2,3,4,5,6]','{}']){process.env.RECONCILE_PR_NUMBERS=value;await assert.rejects(()=>reconcile(f.args),/Invalid reconciliation shard/)}
 process.env.RECONCILE_PR_NUMBERS='[32]';await reconcile(f.args);assert.equal(f.published.length,31);
});

test('failed collection clears a stale report',async()=>{
 const f=fixture(1);f.args.run=()=>{throw new Error('API unavailable')};await reconcile(f.args);
 assert.equal(f.checks[0].conclusion,'neutral');assert.equal(f.errors.length,1);
});

test('failure warning names the cause',async()=>{
 const f=fixture(1);const warnings=[];f.args.core.warning=w=>warnings.push(w);
 f.args.publishReport=async()=>{throw new Error('Server Error\nstack')};await reconcile(f.args);
 assert.deepEqual(warnings,['PR #1: reconciliation failed: Server Error']);
});

test('a transient GitHub error while publishing is retried with a fresh evaluation',async()=>{
 const f=fixture(1);let attempts=0;const sleeps=[];f.args.sleep=async ms=>sleeps.push(ms);
 f.args.publishReport=async args=>{attempts++;if(attempts<3)throw new TypeError('fetch failed');f.published.push(args.result.pr_number)};
 await reconcile(f.args);
 assert.equal(attempts,3);assert.equal(f.calls.length,3);assert.deepEqual(sleeps,[5000,15000]);
 assert.deepEqual(f.published,[1]);assert.equal(f.checks.length,0);assert.equal(f.errors.length,0);
});

test('a persistent transient error still fails closed after the retries',async()=>{
 const f=fixture(1);let attempts=0;
 f.args.publishReport=async()=>{attempts++;throw Object.assign(new Error('Service Unavailable'),{name:'HttpError',status:503})};
 await reconcile(f.args);
 assert.equal(attempts,3);assert.equal(f.checks[0].conclusion,'neutral');assert.equal(f.errors.length,1);
});

test('non-transient errors and evaluator exits are not retried',async()=>{
 for(const fail of [
  f=>{f.args.publishReport=async()=>{throw Object.assign(new Error('Not Found'),{name:'HttpError',status:404})}},
  f=>{f.args.publishReport=async()=>{throw new Error('Review snapshot changed or incomplete')}},
  f=>{f.args.run=()=>{throw Object.assign(new Error('Command failed\nfetch failed'),{stderr:'Error: GitHub API error 502\n'})}},
 ]){
  const f=fixture(1);let sleeps=0;f.args.sleep=async()=>{sleeps++};fail(f);
  const calls=f.calls.length;await reconcile(f.args);
  assert.equal(sleeps,0);assert.equal(f.checks[0].conclusion,'neutral');assert.equal(f.errors.length,1);assert.ok(f.calls.length-calls<=1);
 }
});

test('failure warning prefers the evaluator stderr over the exec message',async()=>{
 const f=fixture(1);const warnings=[];f.args.core.warning=w=>warnings.push(w);
 f.args.run=()=>{throw Object.assign(new Error('Command failed: /tmp/green-lane-check\nError: failed to fetch PR: GitHub API error 502\n'),{stderr:'Error: failed to fetch PR: GitHub API error 502\n'})};
 await reconcile(f.args);
 assert.deepEqual(warnings,['PR #1: reconciliation failed: Error: failed to fetch PR: GitHub API error 502']);
});
