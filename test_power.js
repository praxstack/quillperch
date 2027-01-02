const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const web = "kindle/offline/web/";
const nowPage = fs.readFileSync("now.js","utf8");
const newDay = nowPage.slice(nowPage.indexOf("function turnDay("),nowPage.indexOf("function unfinished("));
function page() {
  let time = 10000;
  const events = {}, battery = {style:{}}, c = vm.createContext({illustratedTap:{opened(){}},whenGiven:"",deskLeaves:()=>false,paintPicks(){},screenText:x=>x,
    Date:{now:()=>time}, state:{tasks:[],done:[],extra:[],events:[]}, clockDelta:0,
    document:{addEventListener:(name,fn)=>events[name]=fn,createElement:()=>battery,body:{appendChild(){}}},
    setTime:v=>time=v, events, battery
  });
  c.window = c;
  vm.runInContext(newDay,c);
  for (const name of ["commands","power"]) vm.runInContext(fs.readFileSync(web+name+".js","utf8"),c);
  return c;
}
test("battery, activity, timers and Always",()=>{
  const c=page(), power=c.deskPower();
  assert.equal(power.want(),"awake");
  // A swipe reaches the Kindle page as one mousewheel event and nothing else.
  for(const key of ["touchstart","mousedown","keydown","input","click","mousewheel"]) {
    c.setTime(c.Date.now()+600000);
    assert.equal(power.want(),"idle");
    c.events[key]();
    assert.equal(power.want(),"awake");
  }
  c.setTime(c.Date.now()+600000);
  c.state.end=c.Date.now()+1;
  assert.equal(power.want(),"awake");
  c.setTime(c.state.end);
  assert.equal(power.want(),"awake");
  c.state.end=0;
  c.setTime(c.Date.now()+599999);
  assert.equal(power.want(),"awake");
  c.setTime(c.Date.now()+1);
  assert.equal(power.want(),"idle");
  assert.equal(c.deskEdits(c.state,{...c.state,awake:"always"})[0].name,"awake");
  c.state.awake="always";
  assert.equal(power.want(),"awake");
  for(const level of [16,15,0,99]){
    power.show(level);
    assert.equal(c.battery.textContent,level<=15?level+"%":"");
  }
});
test("resume accounts for time asleep without hiding a clock change",()=>{
  const c=page();
  c.Date=class extends Date{static now(){return c.time}};
  c.time=Date.parse("2026-12-23T12:00:00Z");
  c.performance={now:()=>0};c.utcShift=0;
  c.state.day="2026-12-23";
  c.document.getElementById=()=>({addEventListener(){}});
  vm.runInContext(fs.readFileSync(web+"guard.js","utf8"),c);
  const bridge={};
  c.deskGuard(bridge,()=>{});
  bridge.sample(1000);
  assert.ok(bridge.check());
  c.time+=3600000;
  bridge.sample(3601000);
  assert.ok(bridge.check());
  c.time+=3600000;
  bridge.sample(3601000);
  c.save=()=>{throw Error("clock held")};
  assert.throws(()=>bridge.check(),/clock held/);
});
test("input after an idle heartbeat immediately tells the watchdog",()=>{
  const c=page();
  let pulses=0;
  const power=c.deskPower(()=>pulses++);
  c.setTime(c.Date.now()+600000);
  assert.equal(power.want(),"idle");
  c.events.touchstart();
  c.events.click();
  assert.equal(pulses,1);
});

// Run the offline bootstrap, guard, input handlers, save queue and timer with
// a controllable browser clock and transport. No DOM blur or real timers.
function offline(watch=false, initial, start="2026-12-23T22:00:00Z",pendingDrafts,draftNotice,repaired) {
  let wall=Date.parse(start), active=0;
  const events={}, nodes={}, requests=[], timers=new Set(), intervals={};
  const noop=()=>{};
  const element=()=>({style:{},children:[],addEventListener:noop,setAttribute:noop,
    insertBefore:noop,appendChild(x){this.children.push(x)},focus:noop,
    querySelector:()=>({focus:noop}),querySelectorAll:()=>[],hasAttribute:()=>false,getAttribute:()=>null});
  const el=id=>nodes[id]||(nodes[id]=element());
  const c=vm.createContext({illustratedTap:{opened(){}},whenGiven:"",deskLeaves:()=>false,paintPicks(){},screenText:x=>x,
    Date:class extends Date{static now(){return wall}},performance:{now:()=>active},
    location:{hash:"#launch"},history:{replaceState:noop},addEventListener:noop,
    document:{head:element(),body:{...element(),insertBefore(x){this.banner=x}},getElementById:el,createElement:element,
      addEventListener(name,fn){(events[name]||=[]).push(fn)}},
    setTimeout(fn,ms){const t={fn,at:active+ms};timers.add(t);return t},clearTimeout:t=>timers.delete(t),
    requestAnimationFrame:fn=>fn(),setInterval(fn,ms){intervals[ms]=fn},
    XMLHttpRequest:class {
      open(m,path){this.route=path.slice(4)} setRequestHeader(){} abort(){}
      send(body){this.body=body; requests.push(this)}
      getResponseHeader(){return this.responseText}
      reply(status,data){this.status=status;this.responseText=JSON.stringify(data);this.onloadend()}
    },
    deskPeer:()=>({draw:noop,show:noop}),deskAgenda:()=>null,deskPull:()=>({battery:noop,close:noop}),setupDaylight:noop,setupConnectors:noop,
    put:noop,putTime:noop,rows:noop,update:noop,show:noop,el,timeText:String,
    readMirror:()=>null,focusPrompts:noop,interruptWelcome:noop,due:()=>[],showFeeds:noop,paintFace:noop,renderView:noop,drawPet:noop,
    blockedSave:false,utcShift:0,clockDelta:0,planDay:start.slice(0,10),planStart:{},editingDay:start.slice(0,10),
    requests,events,intervals, take(route){const i=requests.findIndex(r=>r.route===route);
      assert.ok(i>=0,"missing "+route);return requests.splice(i,1)[0]},
    advance(ms,sleep=false){wall+=ms;if(sleep)return;active+=ms;
      for(const t of [...timers])if(t.at<=active){timers.delete(t);t.fn()}},
    type(id,form,value){const target=typeof id==="string"?el(id):id;
      target.form={id:form};target.value=value;events.input.forEach(fn=>fn({target}))}
  });
  c.window=c;
  vm.runInContext(newDay,c);
  for(const file of ["notes","commands","guard","power","offline"])vm.runInContext(fs.readFileSync(web+file+".js","utf8"),c);
  const state={day:c.planDay,tasks:["","","",""],done:[],duration:25,left:1500,
    history:{},count:0,events:[],extra:[],journal:{},pixelDefaultApplied:true,pet:"cat",reviews:{},...initial};
  c.take("session").reply(200,{state,watch,pendingDrafts,draftNotice,repaired,uptime:10000,epoch:wall/1000,offset:0,
    token:"w",display:"d",revision:"1",sequence:"0",prefix:"p"});
  c.state=c.readerDesk.initial;
  const source=fs.readFileSync("desk.js","utf8");
  for(const [begin,end] of [["function pad","var state"],["function save","function node"],
    ["function init()","var editingDay"],["function secondsLeft","function toggle"],["var drawn =","var active;"]])
    vm.runInContext(source.slice(source.indexOf(begin),source.indexOf(end)),c);
  const faces=fs.readFileSync("faces.js","utf8");
  vm.runInContext(faces.slice(faces.indexOf("function illustrated("),faces.indexOf("// Use the actual controls")),c);
  c.tick();
  c.document.head.children[0].onload();
  return c;
}

for (const watch of [false,true]) for(const minutes of [0,25,180]) {
  test((watch?"reader":"Mac")+" asks after eight hours, timer "+minutes,()=>{
    const start="2026-12-23T22:00:00Z", initial={tomorrow:{date:"2026-12-24",tasks:["New","","",""]}};
    if(minutes)Object.assign(initial,{duration:minutes,left:minutes*60,end:Date.parse(start)+minutes*60000});
    const c=offline(watch,initial,start);
    c.advance(8*3600000,true);
    c.tick();c.tick();
    assert.equal(c.state.day,"2026-12-23");
    assert.ok(!c.state.clockHold);
    c.take("clock").reply(200,{trusted:true,epoch:c.Date.now(),uptime:10000+8*3600000});
    c.tick();c.tick();
    const next=c.take("commands");
    assert.deepEqual(JSON.parse(next.body).args.map(x=>x.kind),["NextDay","SampleClock"]);
    next.reply(200,{id:"p:1",seq:"1",revision:"2"});
    if(minutes){
      const finish=c.take("commands"),ops=JSON.parse(finish.body).args;
      assert.deepEqual(ops.map(x=>x.kind),["Finish"]);
      assert.equal(ops[0].day,minutes===25?"2026-12-23":"2026-12-24");
      finish.reply(200,{id:"p:2",seq:"2",revision:"3"});
    }
    assert.ok(c.readerDesk.readyForBackup());
    assert.equal(c.state.tasks[0],"New");
    assert.equal(c.state.day,"2026-12-24");
    assert.equal(c.state.count,minutes===180?1:0);
    assert.deepEqual({...c.state.history},minutes?{[minutes===25?"2026-12-23":"2026-12-24"]:minutes}:{});
    assert.ok(!c.state.clockHold);
  });
}
for(const [reason,ms] of [["back during sleep",7*3600000],["forward awake",90000]]) {
  test("helper rejects clock moved "+reason,()=>{
    const c=offline();
    Object.assign(c.state,{end:c.Date.now()+1500000});
    c.advance(ms,true);c.tick();
    assert.ok(c.state.end);
    c.take("clock").reply(200,{trusted:false,epoch:c.Date.now()});
    assert.ok(c.state.clockHold);
    assert.equal(c.state.end,0);
    assert.deepEqual({...c.state.history},{});
  });
}
test("continuous typing checkpoints without waiting for blur",()=>{
  const c=offline();
  c.editing=0;
  for(let n=0;n<5;n++){c.type("task","edit","draft "+n);c.advance(100)}
  assert.ok(c.requests.some(r=>r.route==="commands" || r.route==="drafts"));
});

test("idle waits for a save, bounded by two seconds",()=>{
  for(const ack of [true,false]){
    const c=offline(true);
    c.take("lease").reply(204,{wake:0,uptime:10000});
    c.editing=0;c.type("task","edit","read");c.advance(600001);
    const cmd=c.take("commands");
    c.intervals[8000]();
    const idle=()=>c.requests.some(x=>x.route==="lease" && x.body==="idle");
    c.advance(1999);assert.ok(!idle());
    if(ack)cmd.reply(200,{id:"p:1",seq:"1",revision:"2"});
    else c.advance(1);
    assert.ok(idle());
    assert.equal(c.readerDesk.readyForBackup(),ack);
  }
});

function typeAll(c) {
  for(let i=0;i<4;i++){c.editing=i;c.type("task","edit","Today "+i)}
  c.el("next").children=[0,1,2,3].map(()=>({value:""}));
  c.type("notes","journal","Reflection");
  c.el("next").children.forEach((x,i)=>c.type(x,"journal","Tomorrow "+i));
  for(const [id,form,value] of [
    ["q","addcard","Question"],["a","addcard","Answer"],["when","event","2026-12-25"],
    ["hour","event","15:30"],["title","event","Meeting"],["quoteText","quoteForm","A line"],
    ["quoteBy","quoteForm","A name"],["sunLatitude","solarForm","-12."],["sunLongitude","solarForm","89.2"]
  ])c.type(id,form,value);
}
test("every editable box has a draft and restores without submitting",()=>{
  const c=offline();
  typeAll(c);c.advance(499);
  const drafts=Object.fromEntries(JSON.parse(c.take("commands").body).args.filter(x=>x.kind==="SaveDraft").map(x=>[x.name,x.value]));
  for(let i=0;i<4;i++){
    assert.equal(drafts["task"+i].value,"Today "+i);
    assert.equal(drafts.plan.tasks[i],"Tomorrow "+i);
  }
  assert.equal(drafts.plan.notes,"Reflection");
  const pending=JSON.parse(c.take("drafts").body);
  const {quote,solar,...ordinary}=pending;
  assert.deepEqual(ordinary,drafts);
  assert.deepEqual(quote,{quoteText:"A line",quoteBy:"A name"});
  assert.deepEqual(solar,{sunLatitude:"-12.",sunLongitude:"89.2"});
  const reopened=offline(false,{journal:{"2026-12-23":"Saved text"}},undefined,pending);
  assert.equal(reopened.state.journal["2026-12-23"],"Saved text");
  reopened.init();
  assert.equal(JSON.parse(reopened.take("commands").body).args.filter(op=>op.kind==="SaveDraft").length,7);
  for(const id of ["q","a","when","hour","title","quoteText","quoteBy","sunLatitude","sunLongitude"]){
    assert.equal(reopened.el(id).value,c.el(id).value,id);
  }
  assert.ok(!reopened.state.solar && !reopened.state.myQuotes);
});

test("typing during a stalled commit reaches independent draft storage",()=>{
  const c=offline();
  c.state.tasks[1]="Confirmed";c.save();
  const busy=c.take("commands");
  c.editing=0;c.type("task","edit","First");c.advance(250);
  const first=c.take("drafts");
  c.type("task","edit","Latest");c.advance(250);
  const last=c.take("drafts");
  assert.equal(JSON.parse(last.body).task0.value,"Latest");
  assert.ok(!last.body.includes("Confirmed"));
  last.reply(204);first.reply(204);
  assert.ok(!c.readerDesk.readyForBackup());
  busy.reply(200,{id:"p:1",seq:"1",revision:"2"});
  assert.ok(c.take("commands").body.includes("Latest"));
});
test("a wake cannot send an idle request before the watchdog reports it",()=>{
  const c=offline(true);
  c.take("lease").reply(204,{wake:0,uptime:10000});
  c.advance(8*3600000,true);
  c.intervals[8000]();
  assert.equal(c.take("lease").body,"awake");
});

test("a clock change still needs a correction or explicit acceptance after sleep",()=>{
  const c=offline();
  c.advance(7*3600000,true);c.tick();
  c.take("clock").reply(200,{trusted:false,epoch:c.Date.now(),uptime:10000+8*3600000});
  assert.ok(c.state.clockHold);
  const dialog=c.document.body.children.at(-1);
  dialog.parentNode={removeChild(){}};
  dialog.children[2].onclick();
  assert.ok(c.state.clockHold);
});
test("a clock reply delayed across sleep cannot settle a timer",()=>{
  const c=offline();
  c.state.end=c.Date.now()+1500000;
  c.advance(3600000,true);c.tick();
  const reply=c.take("clock"),epoch=c.Date.now();
  c.advance(3600000,true);
  reply.reply(200,{trusted:true,epoch});
  assert.ok(c.state.end && !c.state.clockHold);
  c.tick();
  c.take("clock").reply(200,{trusted:true,epoch:c.Date.now()});
  assert.equal(c.state.history["2026-12-23"],25);
});

test("the Kindle fallback marks a long gap without inventing a second",()=>{
  const c=page();
  c.XMLHttpRequest=class{onloadend=null};
  c.document.createElement=()=>({style:{transform:""}});
  c.setInterval=()=>{};
  vm.runInContext(fs.readFileSync(web+"compat.js","utf8"),c);
  const start=c.performance.now();
  c.setTime(c.Date.now()+8*3600000);
  assert.equal(c.performance.now(),start);
  assert.equal(c.deskClockGap,true);
});
test("each side of the midnight tolerance is preserved",()=>{
  for(const jump of [2000,2001]){
    const c=offline(false,null,"2026-12-23T23:59:59Z");
    c.advance(jump,true);c.tick();
    if(jump>2000)c.take("clock").reply(200,{trusted:false,epoch:c.Date.now(),uptime:10000});
    assert.equal(!!c.state.clockHold,jump>2000);
  }
});
test("input during the two second wait cancels sleep without dropping a save",()=>{
  const c=offline(true);
  c.take("lease").reply(204,{wake:0,uptime:10000});
  c.editing=0;c.type("task","edit","old");c.advance(600001);
  c.intervals[8000]();c.type("task","edit","new");c.advance(2000);
  assert.equal(c.take("lease").body,"awake");
  assert.ok(!c.readerDesk.readyForBackup());
});

test("a tolerated change still needs a check when it changes the date",()=>{
  const c=offline(false,null,"2026-12-23T23:59:40Z");
  c.advance(10000,true);c.deskClockGap=true;c.tick();
  c.take("clock").reply(200,{trusted:true,epoch:c.Date.now(),uptime:10000});
  assert.ok(!c.state.clockHold);
  c.advance(10000);c.tick();
  assert.equal(c.state.day,"2026-12-23");
  c.take("clock").reply(200,{trusted:false,epoch:c.Date.now(),uptime:20000});
  assert.ok(c.state.clockHold);
});

test("failed small write flushes the latest words through the normal save",()=>{
  const c=offline();
  c.editing=1;
  c.type("task","edit","first");c.advance(150);
  const checkpoint=c.take("drafts");
  c.type("task","edit","latest");
  checkpoint.reply(503);
  assert.ok(c.take("commands").body.includes("latest"));
});

test("touch during an idle request sends awake as soon as it returns",()=>{
  const c=offline(true);
  c.take("lease").reply(204,{wake:0});
  c.advance(600000);
  c.intervals[8000]();
  const idle=c.take("lease");
  assert.equal(idle.body,"idle");
  c.events.touchstart[0]();
  idle.reply(204,{wake:0});
  assert.equal(c.take("lease").body,"awake");
});

test("an unreadable draft notice can be closed once",()=>{
  const c=offline(false,null,undefined,null,true);
  const banner=c.document.body.banner;
  assert.match(banner.textContent,/draft.*kept/i);
  banner.children.at(-1).onclick();
  assert.ok(banner.hidden);
  c.save();
  assert.ok(banner.hidden);
});

test("a rebuilt copy is said once, before any other notice",()=>{
  const c=offline(false,null,undefined,null,true,true);
  const banner=c.document.body.banner;
  assert.match(banner.textContent,/damaged.*rebuilt.*latest change/i);
  banner.children.at(-1).onclick();
  assert.match(banner.textContent,/draft.*kept/i);
  banner.children.at(-1).onclick();
  assert.ok(banner.hidden);
  c.save();
  assert.ok(banner.hidden);
});

test("local drafts survive ordinary saves and refresh, then clear individually",()=>{
  const c=offline();
  typeAll(c);c.advance(300);
  const all=c.take("drafts");
  const {quote,solar}=JSON.parse(all.body);
  all.reply(204);
  const cmd=c.take("commands");
  assert.ok(!cmd.body.includes("A line") && !cmd.body.includes("-12."));
  cmd.reply(200,{id:"p:1",seq:"1",revision:"2"});
  const local=c.take("drafts");
  assert.deepEqual(JSON.parse(local.body),{quote,solar});
  local.reply(204);
  c.take("changes").reply(200,{revision:"3"});
  const fresh=JSON.parse(JSON.stringify(c.state));
  delete fresh.drafts.quote;delete fresh.drafts.solar;
  c.take("refresh").reply(200,{revision:"3",sequence:"2",state:fresh});
  assert.deepEqual({...c.state.drafts.quote},quote);
  delete c.state.drafts.quote;
  c.state.myQuotes=[{id:"1".repeat(32),text:quote.quoteText,by:quote.quoteBy}];
  c.save();
  const apply=c.take("commands");
  assert.ok(!apply.body.includes("DiscardDraft"));
  assert.ok(!c.requests.some(r=>r.route==="drafts"));
  apply.reply(200,{id:"p:3",seq:"3",revision:"4"});
  const justSolar=c.take("drafts");
  assert.deepEqual(JSON.parse(justSolar.body),{solar});
  justSolar.reply(204);
  delete c.state.drafts.solar;
  c.save();
  assert.equal(c.take("drafts").body,"{}");
});

test("a failed quote checkpoint stays unsaved until retry succeeds",()=>{
  const c=offline();
  c.el("quoteBy").value="";
  c.type("quoteText","quoteForm","my words");
  c.advance(300);
  c.take("drafts").reply(503);
  if(c.requests.some(r=>r.route==="commands")){
    const clock=c.take("commands");
    assert.deepEqual(JSON.parse(clock.body).args.map(op=>op.kind),["SampleClock"]);
    clock.reply(200,{id:"p:1",seq:"1",revision:"2"});
  }
  assert.ok(!c.readerDesk.readyForBackup());
  assert.equal(c.el("connect").textContent,"Unsaved");
  c.document.body.banner.children.at(-1).onclick();
  const retry=c.take("drafts");
  assert.equal(JSON.parse(retry.body).quote.quoteText,"my words");
  retry.reply(204);
  assert.ok(c.readerDesk.readyForBackup());
});

test("Exit keeps the retry action when saving a local draft fails",()=>{
  const c=offline(false,{lastTrustedMs:Date.parse("2026-12-23T22:00:00Z")});
  c.el("quoteBy").value="";
  c.type("quoteText","quoteForm","a line");
  c.advance(300);
  c.take("drafts").reply(503);
  if(c.requests.some(r=>r.route==="commands"))c.take("commands").reply(200,{id:"p:1",seq:"1",revision:"2"});
  c.el("display").onclick();
  assert.match(c.document.body.banner.textContent,/draft/);
  assert.equal(c.document.body.banner.children.at(-1).textContent,"Retry");
  assert.ok(!c.requests.some(r=>r.route==="exit"));
});

test("a notice has a large enough Close button",()=>{
  const c=offline(false,null,undefined,null,true);
  const button=c.document.body.banner.children.at(-1);
  assert.equal(button.style.minHeight,"44px");
  assert.equal(button.style.minWidth,"44px");
});
