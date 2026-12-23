// Run with Node 22+ and Chrome or Edge. The page and its tests work offline.
import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { once } from "node:events";

const browserPath = [
  process.env.CHROME_BIN,
  "C:/Program Files/Google/Chrome/Application/chrome.exe",
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "/usr/bin/google-chrome", "/usr/bin/chromium",
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
].find(path=>path && existsSync(path));
if (!browserPath) throw Error("Set CHROME_BIN to the browser executable.");
const profile=mkdtempSync(join(tmpdir(),"notification-flow-"));
const browser=spawn(browserPath,[
  "--headless=new","--remote-debugging-pipe","--no-first-run","--disable-background-networking",
  "--disable-extensions","--disable-gpu","--user-data-dir="+profile,"about:blank"
],{stdio:["ignore","ignore","ignore","pipe","pipe"],windowsHide:true});
let sequence=0,buffer="",session;
const pending=new Map(),errors=[];
browser.stdio[4].setEncoding("utf8").on("data",data=>{
  const parts=(buffer+data).split("\0");
  buffer=parts.pop();
  for (const raw of parts) {
    const event=JSON.parse(raw);
    if(event.method==="Runtime.exceptionThrown") errors.push(event.params.exceptionDetails.exception?.description||event.params.exceptionDetails.text);
    if(event.method==="Network.requestWillBeSent"&&/^https?:/.test(event.params.request.url))errors.push("Unexpected network request");
    pending.get(event.id)?.(event);
  }
});
function command(method,params={},sessionId=session){
  return new Promise((resolve,reject)=>{
    const id=++sequence;
    const timer=setTimeout(()=>reject(Error("Timeout in "+method)),30000);
    pending.set(id,event=>{
      pending.delete(id);
      clearTimeout(timer);
      if(event.error) reject(Error(event.error.message));
      else resolve(event.result);
    });
    browser.stdio[3].write(JSON.stringify({id,method,params,sessionId})+"\0");
  });
}
async function evaluate(expression){
  const data=await command("Runtime.evaluate",{expression,awaitPromise:true,returnByValue:true});
  if(data.exceptionDetails)throw Error(data.exceptionDetails.exception?.description||data.exceptionDetails.text);
  return data.result.value;
}
async function viewport(width,height){
  await command("Emulation.setDeviceMetricsOverride",{width,height,deviceScaleFactor:1,mobile:false});
  await evaluate("new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(true))))");
}
try{
  const {targetId}=await command("Target.createTarget",{url:"about:blank"});
  session=(await command("Target.attachToTarget",{targetId,flatten:true})).sessionId;
  await command("Runtime.enable");
  await command("Network.enable");
  await command("Page.enable");
  await command("Page.navigate",{url:new URL("../notification-flow.html",import.meta.url).href});
  for(let n=0;n<100;n++){
    if(await evaluate("document.readyState==='complete' && !!document.querySelector('#chapter')"))break;
    await new Promise(resolve=>setTimeout(resolve,40));
  }
  if(errors.length)throw Error(errors.join("\n"));
  await evaluate("setPlaying(false)");
  await viewport(1366,768);
  // Run the UI controls in the browser so every preset uses the same event path as a click.
  function testCases(){
    const rows=[];
    const assert=(condition,description)=>{if(!condition)throw Error(description)};
    const select=(id,value)=>{
      const target=document.getElementById(id);
      target.value=value;
      assert(target.value===String(value),"Missing option "+value);
      target.dispatchEvent(new Event("change"));
    };
    const click=id=>document.getElementById(id).click();
    const expected={
      0:"direct offline",
      200:"read update public grace multi",
      202:"ok spoof",
      400:"json override",
      401:"missing empty blank malformed basic raw duplicate huge unsigned expired badSignature tampered wrongKey issuer audience algorithm kid noKid type future inactive long badOrder badSub badScope omit-iss omit-aud omit-iat omit-exp omit-sub",
      403:"unknown noScope wrongScope userPost serviceGet noUpdate emptyList partial spoofUser",
      404:"missingRoute",405:"method",413:"large",503:"down certExpired certPeer certCA busy",504:"timeout"
    };
    const cases=Object.entries(expected).flatMap(([status,keys])=>keys.split(" ").map(key=>[key,Number(status)]));
    assert(cases.length===Object.keys(presets).length,"Update the preset matrix");
    for(const [key,status] of cases){
      select("scenario",key);
      click("send");
      setPlaying(false);
      const {result}=trace;
      const origin=status===0?"Client":status===401||status===404||status===405||status===504||(status===503&&key!=="busy")?"Envoy":"Go API";
      assert(result.status===status&&result.origin===origin,key+" returned "+result.status+" from "+result.origin);
      assert(result.reached===(origin==="Go API"||status===504),key+" forwarding");
      assert((timeline.length>firstDelivery)===(status===202),key+" planned boundary");
      assert(timeline.some(s=>s.acceptance)===(status===202),key+" transaction boundary");
      for(let index=0;index<firstDelivery;index++)seekTo(index);
      showTab("response");
      assert(el("detailBody").textContent.includes(status?"HTTP/1.1 "+status:"Connection failed"),key+" response");
      if(result.reason){
        click("inspect");
        assert(timeline[indexNow()].key==="fault",key+" failure navigation");
        click("compare");
        assert(el("detailBody").textContent.includes("→ 2"),key+" successful comparison");
        click("fix");
        setPlaying(false);
        assert([200,202].includes(trace.result.status),key+" repaired");
      }
      rows.push([presets[key],origin+" · "+(status||"connection error"),result.reason?"Verified rejection and retry":"Verified response"]);
    }
    for(const option of deliveryOptions){
      for(const channel of ["both","push","email"]){
        if(option.dataset.channel&&channel!=="both"&&option.dataset.channel!==channel)continue;
        select("channels",channel);
        select("scenario",option.value);
        const scenario=option.value;
        assert(firstHttp===indexNow(),scenario+" start");
        for(let i=firstHttp;i<timeline.length;i++)seekTo(i);
        const faults=timeline.filter(s=>s.key==="fault");
        const status=({conflict:409,retryLimit:503})[scenario]??202;
        assert(trace.result.status===status,scenario+" final HTTP status");
        const commits=timeline.filter(s=>s.key==="commit");
        if(status===202){
          assert(commits.length===1&&timeline.filter(s=>s.key==="claim").length===1,scenario+" duplicate write or publish");
          const receipt=timeline[trace.result.replyStart-1];
          assert(["confirmed","replayed"].includes(receipt.key)&&receipt.body.includes(trace.result.notificationId),scenario+" missing receipt");
          assert(timeline.slice(trace.result.replyStart,firstDelivery).map(s=>s.route.join(" ")).join("|")==="go|go edge|edge client",scenario+" response hops");
          assert(timeline[firstDelivery-1].body.includes(trace.result.notificationId),scenario+" wrong receipt");
          assert(timeline.find(s=>s.key==="claim").body.includes(trace.result.notificationId),scenario+" wrong job");
          assert(timeline.find(s=>s.key==="channelWrite").body.split("\n").length===(channel==="both"?2:1),scenario+" delivery rows");
        }else{
          assert(!commits.length&&timeline.length===firstDelivery&&!timeline.some(s=>s.state.reply==="202"),scenario+" unexpected acceptance");
        }
        assert(timeline.every(s=>s.id===timeline[0].id),scenario+" unrelated request");
        assert(!!faults.length===(option.value!=="normal"),option.value+" failures");
        assert(timeline.at(-1).title,option.value+" last step");
      }
      rows.push(["Delivery · "+option.text,trace.result.status+" · "+(trace.result.notificationId?"One committed job":"No new job"),timeline.at(-1).title]);
    }
    click("reset");
    for(const [route,status] of [202,200,200,200,200,200,200,200].entries()){
      select("scenario",route>0&&route<5?"read":"ok");
      select("endpoint",route);
      assert(trace.result.status===status,"Endpoint "+route);
      rows.push([el("endpoint").selectedOptions[0].text,String(status),"Matched route"]);
    }
    for(const [i,code] of [202,200,202,403,403,202].entries()){
      el("caller").selectedIndex=i;
      el("caller").dispatchEvent(new Event("change"));
      assert(trace.result.status===code,"Caller "+i);
      if(code===202){
        assert(timeline[firstDelivery-1].label===el("caller").selectedOptions[0].text,"Receipt sent to wrong caller");
      }
      rows.push([el("caller").selectedOptions[0].text+" caller",String(code),code===202?"Receipt returned to selected caller":"Caller identity applied"]);
    }
    for(const i of [2,5]){
      el("caller").selectedIndex=i;
      el("caller").dispatchEvent(new Event("change"));
      select("scenario","normal");
      assert(request.caller===i&&timeline[firstDelivery-1].label===el("caller").options[i].text,"Preset changed the sender");
    }
    rows.push(["Delivery caller selection","OKR Service or future gateway","Original caller retained through the response"]);
    click("reset");
    click("edit");click("advance");
    assert(el("tokenChecks").textContent.includes("401 · Envoy"),"Live validation preview");
    click("issue");
    assert(trace.result.status===401,"Advance time");
    click("edit");click("restoreToken");click("tamper");
    assert(trace.result.reason.includes("modified"),"Tamper");
    click("edit");click("restoreToken");
    el("claims").value="{";
    click("issue");
    assert(el("editor").open&&el("editError").textContent,"Malformed JSON accepted");
    click("restoreToken");
    const claims=JSON.parse(el("claims").value);
    claims.scope="notifications:read";
    el("claims").value=JSON.stringify(claims);
    click("issue");
    assert(trace.result.status===403,"Missing permission");
    click("edit");click("restoreToken");click("issue");
    assert(trace.result.status===202,"Fresh token");
    rows.push(["Token editor","401 → 403 → 202","Clock, altered signature, JSON, scope and reset"]);
    select("scenario","expired");
    select("endpoint","6");
    assert(trace.result.status===200,"Public endpoint required JWT");
    rows.push(["Expired token on public route","200","JWT skipped"]);
    click("reset");
    click("edit");
    document.querySelector('[data-pane="headersPane"]').click();
    el("jwtHeader").value=JSON.stringify({...request.header,kid:"unknown"});
    click("issue");
    assert(trace.result.status===401&&trace.result.origin==="Envoy","Custom key ID");
    click("edit");click("restoreToken");
    document.querySelector('[data-pane="bodyPane"]').click();
    el("payload").value='{"caller_id":"override"}';
    click("issue");
    assert(trace.result.status===400&&trace.result.origin==="Go API","Body override");
    rows.push(["Custom key ID and request body","401 and 400","Header and body editors"]);
    select("scenario","spoof");
    const hop=trace.steps.findIndex(s=>s.route.join(" ")==="secure go");
    assert(hop>0&&!trace.steps[hop].body.includes("Bearer"),"Bearer token crossed mTLS hop");
    assert(trace.steps[hop].body.includes("X-PMF-Principal-ID: okr-service"),"Verified ID");
    seekTo(hop);
    showTab("request");
    assert(el("detailBody").textContent.includes("Authorization: Bearer"),"Original request tab");
    showTab("validation");
    assert(el("detailBody").textContent.includes("Mutual TLS"),"TLS validation missing");
    assert(el("location").textContent.includes("envoy.yaml.tmpl")&&el("excerpt").textContent.length,"Source details");
    rows.push(["mTLS request inspection","Verified identity","Bearer removed and source shown"]);
    for(const [seconds,expected] of [[929,202],[930,401]]){
      click("edit");el("clock").value=seconds;click("issue");
      assert(trace.result.status===expected,"Clock boundary "+seconds);
      rows.push(["Simulated time +"+seconds+"s",String(expected),"30-second tolerance boundary"]);
    }
    click("reset");
    const writes=timeline.filter(s=>s.phase==="Transaction");
    assert(writes.map(s=>s.key).join(",")==="begin,reserve,inboxWrite,channelWrite,outboxWrite,commit,confirmed","Transaction ordering");
    assert(writes.slice(0,-1).every(s=>s.route.join(" ")==="go db")&&writes.at(-1).route.join(" ")==="db go","Transaction ownership");
    assert(timeline[33].phase==="Transaction"&&timeline[33].route.join(" ")==="go db","Step 34 must be a Go write");
    seekTo(trace.result.replyStart-1);
    showTab("response");
    assert(el("detailBody").textContent.includes("Waiting")&&el("stageBadge").textContent.includes("05"),"Premature response");
    rows.push(["Go owns the transaction","One transaction before 202","Step 34 writes from Go to PostgreSQL. Commit confirmed before response"]);
    for(let i=trace.result.replyStart;i<firstDelivery;i++){
      seekTo(i);
      assert(timeline[i].body===trace.result.response,"Receipt changed in transit");
      assert(el("detailBody").textContent.includes("committed in PostgreSQL"),"Missing commit status");
    }
    assert(JSON.parse(trace.result.response.split("\n\n")[1]).notification_id===trace.result.notificationId,"JSON receipt");
    rows.push(["Receipt forwarding","Go → Envoy → caller","Same 202 JSON and notification ID on each hop"]);
    select("scenario","lostResponse");
    const retry=timeline.find(s=>s.key==="recovery"&&s.route.join(" ")==="client edge");
    assert(retry.body.includes(idempotencyHeader())&&timeline.find(s=>s.key==="reserve").body.includes(idempotencyHeader()),"Retry key changed");
    assert(timeline.filter(s=>s.key==="outboxWrite").length===1&&timeline.some(s=>s.key==="replayed"),"Receipt not reused");
    rows.push(["Lost response replay","Same key, one outbox event","Original receipt recovered"]);
    select("scenario","retryLimit");
    assert(timeline.filter(s=>s.key==="backoff").map(s=>s.state.client).join(",")==="Wait 6s,Wait 12s,Wait 23s,Wait 44s,Wait 60s","Retry schedule");
    assert(timeline.at(-1).state.reply==="503"&&timeline.every(s=>!s.acceptance||s.state.db),"Retry exhaustion");
    rows.push(["Caller retry exhaustion","Five delays then 503","Six failed attempts without acceptance"]);
    select("scenario","commitRolledBack");
    const attempts=timeline.filter(s=>s.key==="begin");
    assert(attempts.length===2&&timeline.filter(s=>s.key==="confirmed").length===1,"Rolled back transaction not restarted");
    rows.push(["Rollback and retry","Two attempts with one commit","Receipt only after successful retry"]);
    click("reset");
    select("chapter","0");
    click("next");click("prev");
    assert(indexNow()===0,"Step controls");
    document.body.dispatchEvent(new KeyboardEvent("keydown",{key:"ArrowRight",bubbles:true}));
    assert(indexNow()===1,"Keyboard navigation");
    el("scrub").value=firstDelivery+1;
    el("scrub").dispatchEvent(new Event("input"));
    assert(indexNow()===firstDelivery+1,"Seek");
    click("restart");
    assert(playing&&indexNow()===0,"Replay");
    setPlaying(false);
    function crossBoundary(index){
      position=index-.01;
      playing=true;
      lastFrame=100;
      animate(300);
      assert(!playing,"Expected automatic pause at "+index);
    }
    crossBoundary(firstDelivery);
    assert(indexNow()===firstDelivery-1,"Response pause");
    select("scenario","missing");
    crossBoundary(trace.result.replyStart);
    assert(indexNow()===trace.result.replyStart,"Failure pause");
    rows.push(["Timeline controls","Pause on response and failure","Replay, seek, keyboard, phase and step controls"]);
    return rows;
  }
  const rows=await evaluate("("+testCases.toString()+")()");
  for (const [width,height] of [[320,780],[390,844],[768,1024],[1024,768],[1366,768]]){
    await viewport(width,height);
    const overflow=await evaluate(`(async()=>{
      for (const value of ["missing","ok","normal","timeout"]){
        el("scenario").value=value;
        changePreset();
        await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
        if(trace.result.notificationId){
          seekTo(33);
          if(document.documentElement.scrollWidth>innerWidth+1)return value+" transaction overflow";
          seekTo(firstDelivery-1);
          if(document.documentElement.scrollWidth>innerWidth+1)return value+" receipt overflow";
        }
        seekTo(timeline.length-1);
        if(document.documentElement.scrollWidth>innerWidth+1)return value+" "+document.documentElement.scrollWidth+" > "+innerWidth;
      }
      return "";
    })()`);
    if(overflow)throw Error("Horizontal overflow "+overflow);
    rows.push([width+" × "+height,"No horizontal page overflow","Request, delivery and failure rendered"]);
  }
  if(!errors.length) console.log(JSON.stringify(rows));
  if(errors.length)throw Error(errors.join("\n"));
}finally{
  const closed=once(browser,"exit");
  if(browser.exitCode===null){
    await command("Browser.close",{},null).catch(()=>browser.kill());
    await closed;
  }
  rmSync(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
