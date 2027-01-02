// Run from the project root with node --test test_now.js
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs"), vm = require("node:vm");
const today = "2026-12-23";
function desk(extra = {}) {
  const nodes = {}, events = {};
  function listen(name, fn) {
    const before = events[name];
    events[name] = before ? e=>{before(e);fn(e);} : fn;
  }
  function element(tag) {
    const attrs = {};
    return {tag, set id(v){this._id=v;nodes[v]=this;}, get id(){return this._id;}, children: [], style:{}, clientWidth:600, clientHeight:800,
      set innerHTML(v) { this.children = []; }, appendChild(n) {this.children.push(n); return n;},
      removeChild(n) { this.children.splice(this.children.indexOf(n),1); },
      getAttribute(k){return attrs[k];}, setAttribute(k,v){attrs[k]=v;}, hasAttribute(k){return k in attrs;}, removeAttribute(k){delete attrs[k];},
      querySelectorAll(){return [];}, focus(){}, blur(){}};
  }
  const el = id => nodes[id] || (nodes[id]=element("div"));
  const c = vm.createContext({deskLeaves:()=>false,paintPicks(){},screenText:x=>x,el,events,addEventListener:listen, document:{addEventListener:listen,createElement:element, body:element("body"),createTextNode:t=>({textContent:t}),querySelector:()=>null},
    state:{tasks:["Read","","Write",""],done:[],day:today,left:1500,duration:25,view:"now",history:{},count:0,extra:[],events:[],...extra},
    stamp:Date.parse(today+"T10:00Z"), deskEpoch:()=>c.stamp, now:()=>new Date(c.stamp), day:()=>today,
    offset:n=>new Date(c.stamp+n*86400000).toISOString().slice(0,10), utcShift:0,clockDelta:0,
    pad:String,setTimeout:()=>1,clearTimeout(){},save(){},rows(){},leaveKeyboard(){},scrollTo(){},newEventID:()=>"a".repeat(32),
    put:(id,t)=>el(id).textContent=t,putTime:(id,t)=>el(id).textContent=t,node:(tag,id,t)=>el(id).appendChild({...element(tag),textContent:t}),
    planDay:null,showFeeds(){},timeText:String,readMirror:()=>null,due:()=>[],paintFace(){},illustratedTap:{opened(){}},quoteToday:()=>"",drawPet:()=>"",agenda:null,drawn:"",themes:[],whenGiven:""});
  c.window=c;
  function run(file, start, end) {
    let s=fs.readFileSync(file,"utf8");
    if(start) s=s.slice(s.indexOf(start),s.indexOf(end,s.indexOf(start)));
    vm.runInContext(s,c,{filename:file});
  }
  run("views.js");
  run("kindle/offline/web/commands.js");
  run("now.js");
  run("kindle/offline/web/notes.js");
  run("faces.js","function illustrated(", "// Use the actual controls");
  run("desk.js","function show(", "function pad(");
  run("desk.js","var panelTrigger", "function hostedDraft(");
  run("desk.js","function reset(", "function due()");
  run("desk.js","var drawn =", "var active;");
  run("desk.js","function week()", "function identifyEvents");
  c.find = text => {
    function find(n) {return n.textContent===text ? n : (n.children||[]).map(find).find(Boolean);}
    return [el("viewBox"),el("focusSheet")].map(find).find(Boolean);
  };
  c.click = title => {const b=c.find(title); assert.ok(b,title); b.onclick();};
  c.submit = text => {el("focusText").value=text;el("focusForm").onsubmit({preventDefault(){}});};
  return c;
}
test("Now skips blanks, wraps, saves each step and stops at the last task",()=>{
  const c=desk();
  c.tick();
  assert.equal(c.chosenView(),"now");
  assert.ok(c.find("Read"));
  c.click("Next step"); c.submit("Turn page");
  assert.equal(c.state.step0.text,"Turn page");
  c.click("Something else"); assert.ok(c.find("Write")); assert.ok(!c.find("Turn page"));
  c.click("Something else"); assert.ok(c.find("Turn page"));
  c.click("Start"); c.click("Pause"); assert.equal(c.state.end,0);
  c.click("Start"); c.click("Done"); c.click("Done");
  assert.ok(!c.state.end && !c.find("Start") && c.find("All done. Enjoy the rest of your day."));
});
test("the bar changes at most 25 times over the whole block",()=>{
  const c=desk();
  c.tick(); c.click("Start");
  const widths=new Set();
  for(let i=0;i<1500;i++){c.renderView();widths.add(c.el("nowFill").style.width);c.stamp+=1000;}
  assert.ok(widths.size>1 && widths.size<=25);
  c.tick(); assert.equal(c.el("nowFill").style.width,"0%");
});
test("five minutes of focus count once. The choice adds only completed time",()=>{
  for(const more of [true,false]){
    const c=desk({rest:true,left:300,duration:5});
    c.tick(); c.click("Just 5 minutes");
    assert.equal(c.state.rest,false);
    c.stamp+=300000; c.tick(); c.tick();
    assert.equal(c.state.history[today],5);
    c.click(more?"Keep going":"That's enough");
    assert.equal(c.state.history[today],5);
    if(more){assert.equal(c.state.left,1200); c.stamp+=1200000;c.tick();}
    assert.equal(c.state.history[today],more?25:5);
    assert.ok(!c.state.end);
  }
});
test("park without moving the deadline and place without replacing saved text",()=>{
  for(const action of ["Priority","Tomorrow","Dismiss"]){
    const c=desk({tomorrow:{date:"2026-12-24",tasks:["Saved","","",""]}});
    c.tick();c.click("Start"); const end=c.state.end;
    c.click("Park it");c.submit("Library");
    assert.equal(c.state.end,end);assert.ok(c.find("Read"));
    assert.equal(c.state.captures[0].done,false);
    c.stamp=end;c.tick();assert.ok(c.find("Library"));c.click(action);
    assert.equal(c.state.captures[0].done,true);
    assert.deepEqual([...c.state.tasks],["Read",action==="Priority"?"Library":"","Write",""]);
    assert.deepEqual([...c.state.tomorrow.tasks],["Saved",action==="Tomorrow"?"Library":"","",""]);
  }
});
test("restart only after a gap, skip once, keep existing priorities",()=>{
  const c=desk({day:"2026-12-21"});
  c.init(); c.tick(); assert.ok(c.find("Welcome back"));assert.ok(c.find("What is one small thing for today?"));
  c.click("Skip"); c.init();c.tick();assert.ok(!c.find("Welcome back"));
  const d=desk({day:"2026-12-21"});d.init();d.tick();d.submit("Open book");
  assert.deepEqual([...d.state.tasks],["Read","Open book","Write",""]);
  const e=desk({day:"2026-12-22"});e.init();e.tick();assert.ok(!e.find("Welcome back"));
});
test("a welcome waits for an idle desk and never shares a full screen view",()=>{
  for (const busy of [
    c=>c.page("plan"), c=>c.openPriority(0,"Read"), c=>c.useView("now"),
    c=>c.document.body.setAttribute("data-writing","journal"),
    c=>{c.el("frame").hidden=true;}, c=>{c.state.end=c.stamp+60000;}
  ]) {
    const c=desk({view:"desk"});
    c.tick(); busy(c); c.welcomeDue=true; c.tick();
    assert.ok(!c.find("Welcome back"));
    assert.equal(c.state.restartDay,undefined);
    c.page("home"); c.show("edit",false); c.el("frame").hidden=false;
    c.document.body.removeAttribute("data-writing"); c.state.end=0; c.tick();
    assert.ok(c.find("Welcome back"));
    assert.equal(c.shown.view,"");
  }
  const c=desk({day:"2026-12-20"});
  c.init(); c.tick(); c.tick();
  assert.ok(c.find("Welcome back"));
  assert.equal(c.shown.view,"");
  c.click("Skip");
  assert.equal(c.shown.view,"now");
});
test("navigation closes the welcome before the next tick and keeps its exact draft",()=>{
  for (const open of [c=>c.page("review"), c=>c.openPriority(1,""), c=>c.useView("now")]) {
    const c=desk({view:"desk",day:"2026-12-20"}), words="  start reading  ";
    c.init(); c.tick();
    c.state.drafts={park:{text:"Existing thought"},task0:{day:today,value:"Existing draft"}};
    c.el("focusText").value=words;
    let saved;
    c.save=()=>{saved=JSON.parse(JSON.stringify(c.state));};
    open(c);
    assert.equal(c.el("focusSheet").hidden,true);
    assert.equal(c.focusPanel,"");
    c.tick(); assert.ok(!c.find("Welcome back"));
    assert.equal(saved.drafts.welcome.text,words);
    assert.equal(saved.drafts.park.text,"Existing thought");
    assert.equal(saved.drafts.task0.value,"Existing draft");
    assert.equal(saved.tasks[1],"");
  }
});
test("an interrupted welcome resumes on home and clears only with a saved priority",()=>{
  const c=desk({view:"desk",day:"2026-12-20"}), words="  Read a page ";
  c.init(); c.tick();
  const input=c.el("focusText");
  input.value=words; input.oninput();
  const d=desk(JSON.parse(JSON.stringify(c.state)));
  d.page("plan"); d.init(); d.tick(); assert.ok(!d.find("Welcome back"));
  d.page("home"); d.tick(); assert.equal(d.el("focusText").value,words);
  const before=JSON.parse(JSON.stringify(d.state));
  d.save=()=>false; d.submit(words);
  assert.equal(d.state.drafts.welcome.text,words);
  assert.equal(d.state.tasks[1],"");
  d.save=()=>true; d.submit(words);
  assert.equal(d.state.tasks[1],words.trim());
  assert.equal(d.state.drafts.welcome,undefined);
  assert.ok(d.deskEdits(before,d.state).some(op=>op.kind==="DiscardDraft" && op.name==="welcome"));
  assert.ok(!d.find("Welcome back"));
});
test("a desk decision or a conflict review interrupts the welcome until dismissed",()=>{
  for (const open of [c=>c.showKept([],()=>{}), c=>c.reviewDeskEdits([],()=>{}), c=>c.readerDesk.oldPriority(0,{day:today,value:"old"})]) {
    const c=desk({view:"desk",day:"2026-12-20"});
    c.init(); c.tick(); c.el("focusText").value="Keep this";
    const create=c.document.createElement;
    c.document.createElement=tag=>({...create(tag),querySelector:()=>create("button")});
    c.document.getElementById=c.el;
    c.el("frame").addEventListener=c.document.addEventListener=()=>{};
    c.performance={now:()=>0};
    vm.runInContext(fs.readFileSync("kindle/offline/web/guard.js","utf8"),c);
    c.readerDesk={}; c.deskGuard(c.readerDesk,()=>{});
    open(c);
    assert.equal(c.el("focusSheet").hidden,true);
    assert.equal(c.state.drafts.welcome.text,"Keep this");
    c.document.querySelector=()=>c.document.body.children[0];
    c.focusPrompts();
    assert.ok(!c.find("Welcome back"));
  }
});
test("week only shows days with work",()=>{
  const c=desk({history:{"2026-12-20":10,[today]:5}});
  c.week();assert.equal(c.el("bars").children.length,2);
  assert.match(c.el("weekTotal").textContent,/15m this week$/);
});
test("page edits carry captures and reject a stale step or occupied slot",()=>{
  const c=desk(),old=c.state, row={id:"a".repeat(32),text:"tea",at:c.stamp,done:false};
  const next={...old,step0:{task:"Read",text:"open"},captures:[row]};
  const ops=c.deskEdits(old,next);
  assert.deepEqual(Array.from(ops,o=>o.kind).sort(),["AddCapture","SetNext"]);
  assert.equal(c.rebaseEdits(ops,old,{...old,tasks:["New","","",""]}),null);
  const place=c.deskEdits(next,{...next,tasks:["Read","tea","Write",""],captures:[{...row,done:true}]});
  assert.ok(place.some(op=>op.kind==="DoneCapture"));
  assert.equal(c.rebaseEdits(place,next,{...next,tasks:["Read","other","Write",""]}),null);
});
test("an open editor survives the deadline and a long thought keeps its full text",()=>{
  const c=desk();
  c.tick(); c.click("Just 5 minutes"); c.click("Park it");
  const input=c.el("focusText"), words="Read chapter ".repeat(15).trim();
  input.value=words;
  c.stamp=c.state.end; c.tick();
  assert.equal(input,c.el("focusText")); assert.equal(input.value,words);
  c.submit(words); c.click("That's enough");
  c.click("Priority"); c.submit("Read");
  assert.equal(c.state.tasks[1],"Read");
  assert.equal(c.state.captures[0].text,words);assert.equal(c.state.captures[0].done,true);
});
test("a remote completion leaves the timer running and a stale choice cannot start another timer",()=>{
  const c=desk();
  c.tick();c.click("Start");
  const end=c.state.end;
  c.state.done=[true,false,true];c.tick();
  assert.equal(c.state.end,end);
  c.toggle(); c.toggle(); c.tick();
  assert.equal(c.state.end,end);
  const d=desk();
  d.tick(); d.click("Just 5 minutes"); d.stamp=d.state.end;d.tick();
  const stale=d.find("Keep going");
  d.reset(50,false);
  stale.onclick();
  assert.equal(d.state.duration,50); assert.equal(d.state.end,0);
});
test("an occupied priority and plan leave the thought available",()=>{
  const c=desk({tasks:["A","B","C","D"],tomorrow:{date:"2026-12-24",tasks:["Q","R","S","T"]}});
  c.tick();c.click("Start");c.click("Park it");c.submit("New");
  c.stamp=c.state.end;c.tick();c.click("Tomorrow");c.click("Priority");
  assert.equal(c.state.captures[0].done,false);
  assert.equal(c.state.tasks.join(""),"ABCD");assert.equal(c.state.tomorrow.tasks.join(""),"QRST");
});
test("do not switch the step to a replaced priority or clear an unsaved input",()=>{
  const c=desk();
  c.tick();c.click("Next step");c.state.tasks[0]="New";c.tick();c.submit("Mine");
  assert.equal(c.el("focusText").value,"Mine");
  assert.equal(c.state.step0,undefined);
  c.click("Cancel"); c.click("Next step");
  c.save=()=>false; c.submit("Still here");
  assert.equal(c.state.step0,undefined);assert.equal(c.el("focusText").value,"Still here");
});
test("no offer for a break or a mirrored timer",()=>{
  for(const opts of [{rest:true},{follow:{id:"other",credit:1}}]){
    const c=desk({...opts,duration:5,left:300,end:Date.parse(today+"T10:00Z")});
    c.tick();assert.ok(!c.find("Keep going"));assert.equal(c.state.count,0);
  }
});
test("a paused timer does not end a block or bring back parked thoughts",()=>{
  const c=desk();
  c.tick(); c.click("Start"); c.click("Park it"); c.submit("Later");
  c.click("Pause");
  assert.ok(!c.find("Parked thoughts"));
  c.click("Start"); c.stamp=c.state.end; c.tick();
  assert.ok(c.find("Parked thoughts"));
});
test("a new thought synced during review leaves the displayed row actionable",()=>{
  const c=desk();
  c.tick(); c.click("Start"); c.click("Park it"); c.submit("First");
  c.stamp=c.state.end;c.tick();
  c.state.captures=[{...c.state.captures[0]},{id:"b".repeat(32),text:"Second",at:c.stamp,done:false}];
  c.tick(); c.click("Dismiss");
  assert.equal(c.state.captures[0].done,true);
  assert.ok(c.find("Second"));
});
test("switching to an unfinished task after closing a thought does not alter its timer",()=>{
  const c=desk();
  c.tick(); c.click("Start");const end=c.state.end;
  c.click("Park it");c.submit("Later");c.click("Something else");
  assert.equal(c.state.end,end);assert.ok(c.find("Write"));
});
test("a new tomorrow plan keeps the untouched defaults and skips a draft",()=>{
  const c=desk({drafts:{plan:{tasks:["Read","Draft","Write",""]}}});
  c.tick();c.click("Start");c.click("Park it");c.submit("Library");
  c.stamp=c.state.end;c.tick();c.click("Tomorrow");
  assert.deepEqual([...c.state.tomorrow.tasks],["Read","","Write","Library"]);
  assert.equal(c.state.drafts.plan.tasks[1],"Draft");
});
test("a pending tap cannot finish a different priority after rollover",()=>{
  const c=desk();c.tick();
  const done=c.find("Done");
  c.state.tasks[0]="Replacement";
  c.tick();done.onclick();
  assert.ok(!c.state.done[0]);
});
test("a five minute choice queued before another timer started leaves that timer alone",()=>{
  const c=desk({keepGoing:true,duration:5,left:0,end:0});
  const old=c.state, reset={...old,duration:20,left:1200,localSelected:true,rest:false};
  delete reset.keepGoing;
  const running={...reset,end:c.stamp+1200000};
  assert.equal(c.rebaseEdits(c.deskEdits(old,reset),old,running).length,0);
});
test("Now paints as soon as the helper reveals the frame",()=>{
  const c=desk(), callbacks=[];
  c.requestAnimationFrame=fn=>callbacks.push(fn);
  c.el("view").clientWidth=0;
  c.tick();
  c.el("view").clientWidth=600;
  callbacks.forEach(fn=>fn());
  assert.ok(c.find("Read"));
});
test("the time bar remains available when there is no priority yet",()=>{
  const c=desk({tasks:["","","",""],end:Date.parse(today+"T10:05Z")});
  c.tick();
  assert.equal(c.el("nowFill").style.width,"20%");
});

function fullList() {
  return Array.from({length:100}, (_,i)=>({
    id:i.toString(16).padStart(32,"0"),text:"row "+i,at:100-i,done:false
  }));
}
test("Park it keeps the input at capacity and replaces only the oldest ticked row",()=>{
  const captures=fullList(), c=desk({captures});
  c.tick(); c.click("Start"); c.click("Park it"); c.submit("My thought");
  assert.ok(c.find("Your list is full. Tick some off first."));
  assert.equal(c.el("focusText").value,"My thought");
  assert.equal(c.state.captures,captures);
  captures[1].done=captures[90].done=true;
  c.submit("My thought");
  assert.equal(c.state.captures.length,100);
  assert.ok(c.state.captures.includes(captures[1]));
  assert.ok(!c.state.captures.includes(captures[90]));
  assert.equal(c.state.captures[99].text,"My thought");
});
test("Park it recovers exact typing after restart and clears the draft with the capture",()=>{
  const c=desk(), words=" a line and another ";
  c.tick(); c.click("Start"); c.click("Park it");
  let saved;
  c.save=()=>{saved=JSON.parse(JSON.stringify(c.state));};
  const input=c.el("focusText");
  input.value=words; input.oninput(); input.onblur();
  assert.equal(saved.drafts.park.text,words);
  const d=desk(saved);
  d.init(); d.tick();
  assert.equal(d.el("focusText").value,words);
  const before=JSON.parse(JSON.stringify(d.state));
  d.save=()=>false; d.submit(words);
  assert.equal(d.state.drafts.park.text,words);
  d.save=()=>true; d.submit(words);
  assert.equal(d.state.drafts.park,undefined);
  assert.deepEqual(Array.from(d.deskEdits(before,d.state),op=>op.kind),["AddCapture","DiscardDraft"]);
});
test("a welcome is recorded on display and a synced welcome suppresses a pending one",()=>{
  const c=desk({day:"2026-12-20"}), old=JSON.parse(JSON.stringify(c.state));
  c.init(); c.tick();
  assert.equal(c.state.restartDay,today);
  assert.ok(c.deskEdits(old,c.state).some(op=>op.kind==="RestartShown" && op.value===today));
  const d=desk({day:old.day});
  d.init(); d.state.restartDay=c.state.restartDay; d.tick();
  assert.ok(!d.find("Welcome back"));
  const e=desk({day:old.day});
  e.init();e.tick();e.el("focusText").value="My words";e.state.day="2026-12-24";
  e.focusPrompts();
  assert.equal(e.el("focusText").value,"My words");
});
test("two five minute taps start one block and a late answer starts a fresh twenty",()=>{
  const c=desk(), starts=[];
  c.save=()=>{if(c.state.end) starts.push(c.state.end);};
  c.tick(); const tap=c.find("Just 5 minutes").onclick;
  tap(); const end=c.state.end; c.stamp+=120; tap();
  assert.deepEqual(starts,[end]);
  c.stamp=end+3600000; c.tick();c.stamp+=7200000; c.click("Keep going");
  assert.deepEqual(starts,[end,c.stamp+1200000]);
  c.stamp+=1199999; c.tick(); assert.equal(c.state.history[today],5);
  c.stamp++; c.tick(); assert.equal(c.state.history[today],25);assert.equal(c.state.count,2);
});
test("a queued five minute reset cannot replace a block already started elsewhere",()=>{
  const c=desk(), old=JSON.parse(JSON.stringify(c.state));
  c.tick(); c.click("Just 5 minutes");
  const reset={...c.state,end:0};
  assert.equal(c.rebaseEdits(c.deskEdits(old,reset),old,c.state).length,0);
});

test("only the last local Done pauses focus, once, before the deadline",()=>{
  for (const opts of [{}, {rest:true}, {follow:{id:"external",credit:5}}]) {
    const c=desk({...opts,end:Date.parse(today+"T10:05Z"),left:300,duration:5});
    c.tick(); const end=c.state.end;
    c.click("Done"); assert.equal(c.state.end,end);
    const last=c.find("Done");
    c.stamp+=10000;
    let saves=0;
    c.save=()=>{saves++;};
    last.onclick();
    assert.equal(c.state.end,opts.rest || opts.follow ? end : 0);
    assert.equal(saves,1);
    if (!c.state.end) {
      assert.equal(c.state.left,290);
      c.toggle(); last.onclick(); c.tick(); assert.equal(c.state.end,end);
    }
  }
  const d=desk({tasks:["Only","","",""]});
  d.tick(); d.click("Just 5 minutes"); d.stamp=d.state.end; d.click("Done");
  assert.equal(d.state.history[today],5);
});
test("Park it breaks eviction ties by id even in reverse order",()=>{
  const captures=fullList().reverse(), c=desk({captures});
  captures[0].done=captures[1].done=true;
  captures[0].at=captures[1].at=1;
  c.parkThought(); c.submit("Fresh");
  assert.ok(c.state.captures.includes(captures[0]));
  assert.ok(!c.state.captures.includes(captures[1]));
});
test("old drafts and pasted lines each keep the words separated",()=>{
  const c=desk({drafts:{park:{text:" a\nb\rc\r\nd "}}});
  c.tick();
  const input=c.el("focusText");
  assert.equal(input.tag,"input");
  assert.equal(input.value," a b c d ");
  input.selectionStart=3; input.selectionEnd=6;
  let prevented=false;
  input.onpaste({clipboardData:{getData:()=>"first\r\nsecond\nthird\rlast"},preventDefault(){prevented=true;}});
  assert.ok(prevented);
  assert.equal(input.value," a first second third last d ");
  assert.equal(c.state.drafts.park.text,input.value);
  c.submit(input.value);
  assert.equal(c.state.captures[0].text,"a first second third last d");
});
test("rebasing a thought uses a free done row, respects a retry and keeps both texts on collision",()=>{
  const c=desk(), old=c.state, captures=fullList(), row={...captures[0],text:"different"};
  const op={kind:"AddCapture",value:row};
  assert.equal(c.rebaseEdits([{...op,value:captures[0]}],old,{...old,captures}).length,0);
  captures[1].done=true;
  const [edit]=c.rebaseEdits([op],old,{...old,captures});
  assert.equal(edit.kind,"AddCapture");
  assert.notEqual(edit.value.id,row.id);
  assert.equal(edit.value.text,row.text);
});

// Run the page queue with a fake helper and a controllable draft clock.
function offlinePark(drafts) {
  const c=desk({drafts,view:drafts?.welcome?"desk":"now"}), requests=[], timers=new Map();
  let seq=0;
  Object.assign(c,{
    blockedSave:false, location:{hash:"#grant"},history:{replaceState(){}},
    setInterval(){}, setTimeout(fn,ms){timers.set(++seq,{fn,ms});return seq;},
    clearTimeout(id){timers.delete(id);},
    deskGuard(bridge){Object.assign(bridge,{trusted:()=>0,check:()=>true,blocked:()=>false,hasPrompt:()=>false});},
    deskPeer:()=>({draw(){}}),deskAgenda(){},setupDaylight(){},setupConnectors(){},
    XMLHttpRequest:class {
      open(method,path){this.path=path;}
      setRequestHeader(){}
      send(body){this.body=body;requests.push(this);}
      reply(status,data){this.status=status;this.responseText=JSON.stringify(data);this.onloadend();}
    }
  });
  c.document.head=c.el("head");
  c.document.body.insertBefore=()=>{};
  c.document.getElementById=c.el;
  c.el("edit").querySelector=()=>c.el("cancel");
  vm.runInContext(fs.readFileSync("kindle/offline/web/offline.js","utf8"),c);
  requests.shift().reply(200,{state:c.state,token:"token",display:"key",revision:"1",prefix:"p",sequence:"0"});
  const source=fs.readFileSync("desk.js","utf8");
  vm.runInContext(source.slice(source.indexOf("function save("),source.indexOf("function offset(")),c);
  c.document.head.children[0].onload();
  c.tick(); if (!c.focusPanel) c.parkThought();
  c.type=value=>{
    const input=c.el("focusText");
    input.form=c.el("focusForm");
    input.value=value; if(input.oninput) input.oninput(); c.events.input({target:input});
  };
  c.drafts=()=>[...timers.values()].filter(t=>t.ms===(drafts?.welcome?250:500));
  c.commands=()=>requests.filter(r=>r.path==="/v2/commands");
  c.refresh=()=>requests.filter(r=>r.path==="/v2/refresh").at(-1);
  return c;
}
test("Park it waits 500 ms after the last input before saving once",()=>{
  const c=offlinePark();
  c.type("a");c.type("ab");
  assert.equal(c.commands().length,0);
  assert.equal(c.drafts().length,1);
  c.drafts()[0].fn();
  assert.equal(c.commands().length,1);
  assert.deepEqual(JSON.parse(c.commands()[0].body).args,[{kind:"SaveDraft",name:"park",value:{text:"ab"}}]);
});
test("when the last slot fills during save, restore the box and persist its draft",()=>{
  const c=offlinePark({park:{text:"Save"}}), words="Save these words";
  const fresh={...c.state,captures:fullList(),drafts:{park:{text:"Save"}}};
  c.type(words); c.submit(words);
  const cmd=c.commands().at(-1);
  assert.ok(JSON.parse(cmd.body).args.some(op=>op.kind==="AddCapture"));
  cmd.reply(409);
  c.refresh().reply(200,{state:fresh,revision:"2",sequence:"1"});
  const retry=c.commands().at(-1), body=JSON.parse(retry.body);
  assert.deepEqual(body.args,[{kind:"SaveDraft",name:"park",value:{text:words}}]);
  retry.reply(200,{id:body.id,seq:body.seq,revision:"3"});
  if(c.drafts().length) c.drafts()[0].fn();
  c.refresh().reply(200,{state:{...fresh,drafts:{park:{text:words}}},revision:"3",sequence:body.seq});
  assert.equal(c.readerDesk.readyForBackup(),true);
  assert.equal(c.state.captures.length,100);
  assert.equal(c.state.drafts.park.text,words);
  assert.equal(c.el("focusText").value,words);
  assert.ok(c.find("Your list is full. Tick some off first."));
});

test("hosted Park it also waits for quiet and flushes when leaving the box",()=>{
  const c=desk(), pending=new Map();
  let n=0,saves=0;
  c.setTimeout=(fn,ms)=>{pending.set(++n,{fn,ms});return n;};
  c.clearTimeout=id=>pending.delete(id);
  c.save=()=>{saves++;};
  c.parkThought();
  const input=c.el("focusText");
  input.value="first"; input.oninput(); input.value="second"; input.oninput();
  assert.equal(saves,0);
  assert.equal(pending.size,1);
  assert.equal([...pending.values()][0].ms,500);
  input.onblur();
  assert.equal(saves,1);
  assert.equal(pending.size,0);
  assert.equal(c.state.drafts.park.text,"second");
});

test("a pending dismissal cannot tick a different thought after an id collision",()=>{
  const c=desk(), row=fullList()[0], old={...c.state,captures:[row]};
  const fresh={...old,captures:[{...row,text:"other"},{...row,id:"a".repeat(32)}]};
  const ops=[{kind:"DoneCapture",name:row.id}];
  assert.equal(c.rebaseEdits(ops,old,fresh),null);
});

test("a full list preserves the existing draft exactly and never discards a newer draft",()=>{
  const c=desk(), row={...fullList()[0],id:"b".repeat(32),text:"Keep me"};
  const old={...c.state,drafts:{park:{text:"  Keep me  "}}};
  const ops=c.deskEdits(old,{...old,drafts:{},captures:[row]});
  const full={...old,captures:fullList()};
  const rebased=c.rebaseEdits(ops,old,full);
  assert.deepEqual(Array.from(rebased,op=>op.kind),["SaveDraft"]);
  assert.equal(rebased[0].value.text,old.drafts.park.text);
  const changed={...full,drafts:{park:{text:"Another saved thought"}}};
  assert.equal(c.rebaseEdits(ops,old,changed),null);
  assert.equal(c.rebaseEdits(ops,old,{...changed,captures:[]}),null);
});

test("repeating a dismissal skips only that edit, while conversions still conflict",()=>{
  const c=desk(), row=fullList()[0], old={...c.state,captures:[row]};
  const dismiss={kind:"DoneCapture",name:row.id};
  const preference={kind:"SetPreference",name:"view",value:"desk"};
  for (const captures of [[],[{...row,done:true}]]) {
    const fresh={...old,captures};
    assert.deepEqual(Array.from(c.rebaseEdits([dismiss,preference],old,fresh),op=>op.kind),["SetPreference"]);
    assert.equal(c.rebaseEdits([dismiss],old,fresh).length,0);
    assert.equal(c.rebaseEdits([{kind:"SetPriority",day:today,index:1,value:row.text},dismiss],old,fresh),null);
    assert.equal(c.rebaseEdits([dismiss,{kind:"PlanTomorrow",value:{date:c.offset(1),tasks:old.tasks}}],old,fresh),null);
  }
  assert.equal(c.rebaseEdits([dismiss],old,{...old,captures:[{...row,text:"other",done:true}]}),null);
});

test("welcome keeps typing in memory until quiet, leaving, sleep or exit",()=>{
  for (const finish of [c=>c.drafts()[0].fn(), c=>c.events.focusout(), c=>c.click("Skip"),
    c=>c.page("review"), c=>{c.document.hidden=true;c.events.visibilitychange();}, c=>c.events.pagehide(), c=>c.el("display").onclick()]) {
    const c=offlinePark({welcome:{text:"R"}});
    assert.equal(c.focusPanel,"welcome");
    c.type("Read"); c.type("Read more");
    assert.equal(c.state.drafts.welcome.text,"Read more");
    assert.equal(c.commands().length,0);
    assert.equal(c.drafts().length,1);
    finish(c);
    assert.equal(c.commands().length,1,String(finish));
    assert.deepEqual(JSON.parse(c.commands()[0].body).args,[{kind:"SaveDraft",name:"welcome",value:{text:"Read more"}}]);
  }
});

test("hosted welcome waits for quiet and flushes on navigation",()=>{
  const c=desk({view:"desk",drafts:{welcome:{text:"Hi"}}}), timers=new Map();
  let n=0, saves=0;
  c.save=()=>{saves++;};
  c.setTimeout=(fn,ms)=>{timers.set(++n,{fn,ms});return n;};
  c.clearTimeout=id=>timers.delete(id);
  c.tick();
  const input=c.el("focusText");
  input.value="A";input.oninput();input.value="AB";input.oninput();
  assert.equal(saves,0);
  assert.equal(timers.size,1);
  assert.equal([...timers.values()][0].ms,500);
  c.page("review");
  assert.equal(saves,1);
  assert.equal(timers.size,0);
  assert.equal(c.state.drafts.welcome.text,"AB");
});

function fullDuringTyping(first, second, queued) {
  const c=offlinePark(), fresh={...c.state,captures:fullList(),drafts:{}};
  c.type(first); c.submit(first);
  c.commands()[0].reply(409);
  c.parkThought(); c.type(second);
  if (queued) c.drafts()[0].fn();
  c.refresh().reply(200,{state:fresh,revision:"2",sequence:"1"});
  return {c,fresh};
}
test("a full list returns both thoughts immediately, including an already queued second draft",()=>{
  for (const queued of [false,true]) {
    const {c,fresh}=fullDuringTyping("First","Second",queued), words="First Second";
    assert.equal(c.state.drafts.park.text,words);
    assert.equal(c.el("focusText").value,words);
    assert.ok(c.find("Your list is full. Tick some off first."));
    const retry=c.commands().at(-1), body=JSON.parse(retry.body);
    assert.deepEqual(body.args,[{kind:"SaveDraft",name:"park",value:{text:words}}]);
    retry.reply(200,{id:body.id,seq:body.seq,revision:"3"});
    if(c.drafts().length) c.drafts()[0].fn();
    c.refresh().reply(200,{state:{...fresh,drafts:{park:{text:words}}},revision:"3",sequence:body.seq});
    assert.equal(c.readerDesk.readyForBackup(),true);
    assert.equal(c.commands().length,2);
    assert.equal(c.el("focusText").value,words);
  }
});
test("two thoughts beyond 280 stay separate across restart and save in order",()=>{
  const first="🌱".repeat(139), second="AB";
  const {c}=fullDuringTyping(first,second);
  assert.equal(c.el("focusText").value,first);
  assert.ok(c.el("focusForm").children.at(-1).textContent.includes("280"));
  const [edit]=JSON.parse(c.commands().at(-1).body).args;
  assert.deepEqual(edit,{kind:"SaveDraft",name:"park",value:{text:first,next:second}});
  const d=desk({drafts:{park:edit.value}});
  d.tick();
  assert.equal(d.el("focusText").value,first);
  d.el("focusText").value="First"; d.el("focusText").oninput();
  d.submit("First");
  assert.equal(d.state.drafts.park.text,second);
  assert.equal(d.el("focusText").value,second);
  d.submit(second);
  assert.deepEqual(Array.from(d.state.captures,row=>row.text),["First",second]);
});

test("a newer saved second thought is part of the draft conflict",()=>{
  const c=desk(), row={...fullList()[0],id:"b".repeat(32),text:"First"};
  const old={...c.state,drafts:{park:{text:"First"}}};
  const ops=c.deskEdits(old,{...old,drafts:{},captures:[row]});
  const fresh={...old,captures:fullList(),drafts:{park:{text:"First",next:"Another thought"}}};
  assert.equal(c.rebaseEdits(ops,old,fresh),null);
});

test("a full list keeps a second draft in the same edit as the first thought",()=>{
  const c=desk(), row={...fullList()[0],id:"b".repeat(32),text:"First"};
  const old={...c.state,drafts:{park:{text:"First",next:"Second"}}};
  const ops=c.deskEdits(old,{...old,drafts:{park:{text:"Second"}},captures:[row]});
  const retry=c.rebaseEdits(ops,old,{...old,captures:fullList()});
  assert.equal(retry.length,1);
  assert.equal(retry[0].value.text,"First Second");
});

test("saving the first of two drafts after a refresh leaves the second ready to edit",()=>{
  const park={text:"a".repeat(280),next:"Second"}, c=offlinePark({park});
  c.submit(park.text);
  c.commands()[0].reply(409);
  c.refresh().reply(200,{state:{...c.state,captures:[],drafts:{park}},revision:"2",sequence:"1"});
  assert.deepEqual(JSON.parse(c.commands().at(-1).body).args.map(op=>op.kind),["AddCapture","SaveDraft"]);
  assert.equal(c.state.captures[0].text,park.text);
  assert.equal(c.el("focusText").value,"Second");
  assert.ok(!c.find("Your list is full. Tick some off first."));
});

test("a 280 unit draft survives another edit while its retry is in flight",()=>{
  const first="🌱".repeat(138), words=first+" abc";
  const {c,fresh}=fullDuringTyping(first,"abc",false);
  const retry=c.commands().at(-1), body=JSON.parse(retry.body);
  assert.equal(words.length,280);
  assert.deepEqual(body.args[0].value,{text:words});
  c.type(words.slice(0,-1)+"d");
  c.drafts()[0].fn();
  retry.reply(200,{id:body.id,seq:body.seq,revision:"3"});
  c.refresh().reply(200,{state:{...fresh,drafts:{park:{text:words}}},revision:"3",sequence:body.seq});
  assert.deepEqual(JSON.parse(c.commands().at(-1).body).args,[{kind:"SaveDraft",name:"park",value:{text:first+" abd"}}]);
  assert.equal(c.el("focusText").value,first+" abd");
});

function submittedWhileFull(words) {
  const c=offlinePark(), fresh={...c.state,captures:fullList(),drafts:{}};
  let n=0;
  c.newEventID=()=>String.fromCharCode(97+n++).repeat(32);
  words.forEach((word,i)=>{
    if(i) c.parkThought();
    c.type(word); c.submit(word);
  });
  assert.equal(c.commands().length,1);
  c.commands()[0].reply(409);
  c.refresh().reply(200,{state:fresh,revision:"2",sequence:"1"});
  return {c,fresh};
}
test("two submitted thoughts return together before the first answer",()=>{
  for(const first of ["First","x".repeat(280)]) {
    const {c,fresh}=submittedWhileFull([first,"Second"]);
    const value=first==="First"?{text:"First Second"}:{text:first,next:"Second"};
    assert.deepEqual({...c.state.drafts.park},value);
    assert.equal(c.el("focusText").value,value.text);
    const retry=c.commands().at(-1), body=JSON.parse(retry.body);
    assert.deepEqual(body.args,[{kind:"SaveDraft",name:"park",value}]);
    retry.reply(200,{id:body.id,seq:body.seq,revision:"3"});
    c.refresh().reply(200,{state:{...fresh,drafts:{park:value}},revision:"3",sequence:body.seq});
    assert.equal(c.commands().length,2);
    assert.equal(c.readerDesk.readyForBackup(),true);
  }
});
test("three thoughts too large for both draft fields stay available for review",()=>{
  const words=["a","b","c"].map(x=>x.repeat(280));
  const {c}=submittedWhileFull(words);
  assert.equal(c.commands().length,1);
  assert.equal(c.el("connect").textContent,"Unsaved");
  assert.deepEqual(Array.from(c.state.captures,x=>x.text),words);
});
test("clearing the first returned thought shows and saves the second draft",()=>{
  const c=offlinePark({park:{text:"First",next:"Second"}});
  c.type("");
  assert.equal(c.el("focusText").value,"Second");
  assert.deepEqual({...c.state.drafts.park},{text:"Second"});
  c.drafts()[0].fn();
  assert.deepEqual(JSON.parse(c.commands()[0].body).args,[{kind:"SaveDraft",name:"park",value:{text:"Second"}}]);
});
test("Capture and Park it share typing and a full list returns words to Capture",()=>{
  const c=offlinePark(), fresh={...c.state,captures:fullList(),drafts:{}};
  c.type("Remember"); c.closeSheet();
  c.el("capture").onclick();
  const input=c.el("thought");
  assert.equal(input.value,"Remember");
  input.value="Remember this"; input.oninput();
  assert.equal(c.drafts().length,1);
  c.el("captureForm").onsubmit({preventDefault(){}});
  const first=c.commands()[0], body=JSON.parse(first.body);
  first.reply(200,{id:body.id,seq:body.seq,revision:"2"});
  c.commands()[1].reply(409);
  c.refresh().reply(200,{state:{...fresh,drafts:{park:{text:"Remember"}}},revision:"3",sequence:"1"});
  assert.equal(input.value,"Remember this");
  assert.equal(c.el("captureHint").textContent,"Your list is full. Tick some off first.");
  assert.deepEqual({...c.state.drafts.park},{text:"Remember this"});
});

test("submitting both halves of a recovered draft returns each thought once",()=>{
  const park={text:"A".repeat(280),next:"Second"}, c=offlinePark({park});
  c.newEventID=list=>(list.length?"b":"a").repeat(32);
  c.submit(park.text);
  c.submit(park.next);
  c.commands()[0].reply(409);
  c.refresh().reply(200,{state:{...c.state,captures:fullList(),drafts:{park}},revision:"2",sequence:"1"});
  assert.deepEqual({...c.state.drafts.park},park);
});

test("an empty first box can advance to the next thought on submit",()=>{
  const c=desk({drafts:{park:{text:"",next:"Next words"}}});
  c.tick();
  c.submit("");
  assert.equal(c.el("focusText").value,"Next words");
  assert.deepEqual({...c.state.drafts.park},{text:"Next words"});
});

test("a promotion with a typed title must stay available if its place fills",()=>{
  const c=desk(), row=fullList()[0], old={...c.state,captures:[row]};
  const fresh={...old,tasks:["Read","New","Write",""]};
  const ops=c.deskEdits(old,{...old,tasks:["Read","My own title","Write",""],done:[false,false],captures:[{...row,done:true}]});
  assert.equal(c.rebaseEdits(ops,old,fresh),null);
});

test("delivery before the end of a block leaves the thought review quiet",()=>{
  const c=desk();
  c.tick(); c.click("Start"); c.click("Park it"); c.submit("For the inbox");
  c.state.captures[0].done=true;
  c.stamp=c.state.end; c.tick();
  assert.ok(!c.find("Parked thoughts"));
  assert.equal(c.focusPanel,"");
  assert.equal(c.parked(),undefined);
});

test("See it and unsaved edits label the original words as a parked thought",()=>{
  const c=desk(), words="Keep <this>";
  c.showKept([{items:[{kind:"capture",text:words}]}],()=>{});
  c.reviewDeskEdits([[{kind:"AddCapture",value:{text:words}}]],()=>{});
  for (const dialog of c.document.body.children.slice(-2)) {
    assert.ok(dialog.children.some(node=>node.textContent==="Parked thought\n"+words));
  }
});

test("new IDs check the supplied list and default to calendar events",()=>{
  const c=desk(), source=fs.readFileSync("desk.js","utf8");
  vm.runInContext(source.slice(source.indexOf("function newEventID"),source.indexOf("function schedule()")),c);
  c.crypto={getRandomValues(){}};
  vm.runInContext("Math.random=function(){return 0;}",c);
  const zero="0".repeat(32), one="0".repeat(31)+"1";
  c.state.events=[{id:zero}];
  c.state.captures=[{id:zero},{id:one}];
  assert.equal(c.newEventID(),one);
  assert.equal(c.newEventID(c.state.captures),"0".repeat(31)+"2");
});

test("a full list returns all adds in one batch before newer typing",()=>{
  const c=desk(), full={...c.state,captures:fullList()};
  const ops=["First","Second"].map((text,i)=>({kind:"AddCapture",value:{
    id:(i?"b":"a").repeat(32),at:c.stamp,text,done:false
  }}));
  const park={typing:{text:"Third"}};
  const edits=c.rebaseEdits(ops,c.state,full,park);
  assert.deepEqual(JSON.parse(JSON.stringify(edits)),[
    {kind:"SaveDraft",name:"park",value:{text:"First Second Third"}}
  ]);
  assert.equal(park.returned.text,"First Second Third");
});

test("Daily changes stays with Pixel when the desk look changes", () => {
  const c = desk({theme: "pixel", fixed: true, view: "desk"});
  for (const theme of ["pixel", "shelf", "type", "blueprint", "botanical", "month", "auto", "pixel"]) {
    c.state.theme = theme;
    c.tick();
    assert.equal(c.document.body.getAttribute("data-period"), theme === "pixel" ? "fixed" : "study");
    assert.equal(c.state.fixed, true);
  }
});
