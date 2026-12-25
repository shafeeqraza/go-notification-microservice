import { sleep } from 'k6';
import http from 'k6/http';
import exec from 'k6/execution';
import { Counter } from 'k6/metrics';

if (!/^[a-z2-7]+$/.test(__ENV.RUN_ID || "") || !__ENV.TOKEN0 || open("/run-id") !== __ENV.RUN_ID) {
  throw new Error("Use the isolated Go load fixture");
}
const accepted = new Counter('accepted');
const errors = new Counter('unexpected');
const duplicates = new Counter('duplicates');
const replayBusy = new Counter('replay_overload');
const mismatch = new Counter('id_mismatch');
const failures = new Counter('server_error');
const transport = new Counter('transport_error');
function unexpected(res) {
  errors.add(1);
  if (res.status === 0) transport.add(1);
  if (res.status >= 500) failures.add(1);
}
const busy = new Counter('overloaded');
const scale = {timeUnit:'1s', preAllocatedVUs:32, maxVUs:200};
const duration = __ENV.SECONDS + 's';
const scenario = __ENV.PROFILE === 'stress'
  ? {...scale, executor:'ramping-arrival-rate', startRate:10, stages:[{duration,target:1000}]}
  : {...scale, executor:'constant-arrival-rate', duration, rate:Number(__ENV.RATE)};
export const options = {
  scenarios:{traffic:scenario},
  summaryTrendStats:['med','p(95)','p(99)','max'],
  thresholds:{unexpected:['count==0'],accepted:['count>0']}
};
export default function () {
  const i = exec.scenario.iterationInTest;
  const slot = i % 20;
  const channels = slot < 10 ? ['push','email'] : slot < 15 ? ['push'] : slot < 18 ? ['email'] : [];
  const job = {recipient_id:'test-'+(i%500), type:'load.test', subject:'Load',body:'Synthetic',channels};
  if (channels.includes('email')) job.email='test@example.org';
  const token = __ENV['TOKEN'+Math.floor(exec.instance.currentTestRunDuration/600000)];
  const send = () => http.post('http://edge0:8001/api/v1/notifications',JSON.stringify(job),{
    headers:{Authorization:'Bearer '+token,'Content-Type':'application/json','Idempotency-Key':'load-'+i},
    timeout:'8s',redirects:0});
  const res=send();
  errors.add(0);
  if(res.status===503){busy.add(1);return;}
  if(res.status!==202 || !res.json('notification_id')){unexpected(res);return;}
  accepted.add(1);
  if(i%50===0){
    let replay=send();
    // Mirror the first two gateway backoff steps for replay checks only.
    for(let retry=0; retry<2 && replay.status===503; retry++) {
      replayBusy.add(1);
      sleep(5 * Math.pow(2,retry));
      replay=send();
    }
    duplicates.add(1);
    if(replay.status!==202) unexpected(replay);
    else if(replay.json('notification_id')!==res.json('notification_id')){
      mismatch.add(1);
      errors.add(1);
    }
  }
}
export function handleSummary(data){
  const result={};
  for (const key of ['id_mismatch','server_error','transport_error','replay_overload','accepted','duplicates','unexpected','overloaded','http_reqs','http_req_duration','dropped_iterations']) {
    result[key]=data.metrics[key]?.values || {count:0};
  }
  return {stdout:JSON.stringify(result)+'\n'};
}
