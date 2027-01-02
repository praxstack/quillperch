// Run with node --test test_page_races.js. No browser or helper required.
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const web = "kindle/offline/web/";
const today = "2026-12-23", tomorrow = "2026-12-24";
function run(c, file, start, end) {
  let source = fs.readFileSync(file, "utf8");
  if (start) source = source.slice(source.indexOf(start), source.indexOf(end));
  vm.runInContext(source, c, {filename: file});
}
function desk() {
  const nodes = {}, timers = [], intervals = [];
  function element() {
    return {style: {}, children: [], setAttribute() {}, removeAttribute() {}, hasAttribute() { return false; },
      appendChild(x) { this.children.push(x); if (x.id) nodes[x.id] = x; return x; },
      insertBefore(x) { this.appendChild(x); }, removeChild(x) { this.children.splice(this.children.indexOf(x),1); }, focus() {},
      set innerHTML(v) { this.children = []; }};
  }
  const el = id => nodes[id] || (nodes[id] = element());
  const c = vm.createContext({illustratedTap:{opened(){}},deskLeaves:()=>false,paintPicks(){},screenText:x=>x,state: {day: today, tasks: ["A","B","C","D"], done: [],
    journal: {[today]: "old"}, events: [], extra: []}, el, day: () => today, offset: () => tomorrow,
    document: {body: element(), head: element(), createElement: element, getElementById: el,
      querySelector: () => null, querySelectorAll: () => [], addEventListener() {}},
    node: (tag,id) => el(id).appendChild(element()), put: (id,t) => el(id).textContent = t,
    page(id) { el("home").hidden = id !== "home"; el("peerPanel").style.display = id === "peerPanel" ? "block" : "none"; },
    show(id,on) { el(id).style.display = on ? "block" : "none"; },
    now: () => new Date(today), deskEpoch: () => Date.parse(today), pad: String, tick() {}, save() {}, timers, intervals,
    setTimeout(fn) { timers.push(fn); }, setInterval(fn,ms) { intervals.push({fn,ms}); },
    addEventListener() {}, clearTimeout() {}});
  c.window = c;
  el("view").hidden = el("keyboardBack").hidden = true;
  el("edit").style.display = el("panel").style.display = "none";
  run(c, web + "commands.js");
  return c;
}
test("1. refresh all untouched plan fields without replacing the active input", () => {
  for (let dirty = -1; dirty < 4; dirty++) {
    const c = desk();
    run(c, "desk.js", "var planDay", "function week()");
    c.plan();
    const fields = [c.el("notes"), ...c.el("next").children];
    const input = fields[dirty + 1];
    input.value = "mine";
    c.el("journal").oninput({target: input});
    c.state.journal[today] = "new note";
    c.state.tomorrow = {date: tomorrow, tasks: ["W","X","Y","Z"]};
    if (dirty >= 0) c.state.tomorrow.tasks[dirty] = c.state.tasks[dirty];
    const expected = ["new note", ...c.state.tomorrow.tasks];
    expected[dirty+1] = "mine";
    c.plan();
    assert.deepEqual(fields.map(x => x.value), expected);
    c.commitPlan(true);
    assert.deepEqual([c.state.journal[today], ...c.state.tomorrow.tasks], expected);
  }
});
test("1. queued plans keep unrelated changes and recover a displaced priority", () => {
  const c = desk(), old = c.state, fresh = {...old, tomorrow: {date: tomorrow, tasks: ["new","B","new C","D"]}};
  const [op] = c.rebaseEdits([{kind:"PlanTomorrow", value:{date:tomorrow,tasks:["draft","B","C","mine"]}}], old, fresh);
  assert.deepEqual([...op.value.tasks], ["new","B","new C","mine"]);
  assert.ok(JSON.stringify(op).includes("draft"));
});
test("2. dismiss only displayed and successfully acknowledged recovery entries", () => {
  const c = desk(), sent = [];
  // Exercise the real closure with its transport and dialog replaced.
  const source = fs.readFileSync(web+"offline.js","utf8");
  c.send = (route,token,body,done) => sent.push({body,done});
  c.showKept = (items,away) => c.away = away;
  vm.runInContext('var token, keptRequest=[], banner={hidden:true}, kept=[], told={}, peerPage={draw:function(){}}, say=function(){};'+
    source.slice(source.indexOf("function openKept"),source.indexOf("function say(")), c);
  c.kept = [{name:"A"},{name:"failed"}];
  c.openKept();
  c.kept = [...c.kept,{name:"B"}];
  c.away();
  assert.deepEqual(sent.map(s=>s.body),["A","failed"]);
  sent[1].done(503);
  sent[0].done(204);
  assert.deepEqual(Array.from(c.kept, x=>x.name),["failed","B"]);
});
test("3. a check follows the original text or an explicit rename in the same batch", () => {
  const c = desk(), old = c.state, fresh = {...old,tasks:["Study","B","C","D"]};
  const done = {kind:"SetDone",day:today,index:0,value:true};
  assert.equal(c.rebaseEdits([done],old,fresh), null);
  assert.equal(c.rebaseEdits([done],old,old).length,1);
  assert.equal(c.rebaseEdits([{...done,kind:"SetPriority",value:"Read"},done],old,fresh).length,2);
});
test("4. a full-duration pause retains the mirrored block", () => {
  const c = desk(), old = {...c.state,end:1500000,left:1500,duration:25,follow:{id:"abc",credit:25}};
  const paused = {...old,end:0,localSelected:true};
  assert.equal(c.deskEdits(old,paused)[0].kind,"Pause");
  delete paused.follow;
  assert.equal(c.deskEdits(old,paused)[0].kind,"Reset");
});
test("5. removing a row cannot clear a newer selection or quote mode", () => {
  const c = desk();
  for (const [key,pick] of [["wallpapers","wallpaper"],["myQuotes","quotePick"]]) {
    const old = {...c.state,[key]:[{id:"a"},{id:"b"}],[pick]:"a",quote:"pick"};
    const after = {...old,[key]:[{id:"b"}],[pick]:"",quote:key==="myQuotes"?"mix":"pick"};
    const ops = c.deskEdits(old,after);
    for (const rows of [old[key],after[key]]) {
      const rebased = c.rebaseEdits(ops,old,{...old,[key]:rows,[pick]:"b"});
      assert.equal(rebased.length,rows.length-1);
      assert.ok(rebased.every(op=>op.kind.startsWith("Remove")));
    }
    assert.equal(c.rebaseEdits(ops,old,old).length,ops.length);
    if (key==="myQuotes") assert.ok(!c.rebaseEdits(ops,old,{...old,quote:"mine"}).some(x=>x.name==="quote"));
  }
});
function peer() {
  const c = desk();
  run(c,web+"peer.js");
  c.requests = [];
  c.peer = c.deskPeer((body,done)=>c.requests.push({body,done}),()=>null,()=>false);
  c.peer.show("connected");
  c.el("peerSync").onclick();
  return c;
}
test("6. hide the editor through capture, then restore its draft", () => {
  const c = peer(), edit = c.el("edit");
  edit.style.display = "block";
  c.el("task").value = "private";
  c.el("peerPicture").onclick();
  c.timers.shift()();
  assert.equal(c.requests.at(-1).body,"picture");
  assert.equal(edit.style.display,"none");
  c.requests.at(-1).done(200,{sent:true});
  assert.equal(edit.style.display,"block");
  assert.equal(c.el("task").value,"private");
});
test("6. a new editor, dialog or view cancels the picture", () => {
  for (const id of ["edit","dialog","view","frame"]) {
    const c = peer();
    c.el("peerPicture").onclick();
    if (id==="dialog") c.document.querySelector = () => ({});
    else if (id==="edit") c.el(id).style.display = "block";
    else c.el(id).hidden = id==="frame";
    c.timers.shift()();
    assert.ok(!c.requests.some(r=>r.body==="picture"),id);
  }
});
function agenda() {
  const c = desk();
  run(c,web+"agenda.js");
  c.calendar = c.deskAgenda((r,k,b,done)=>c.reply=done,()=>"token");
  c.reply(200,{calendars:[{id:"one"}],events:[]});
  assert.ok(c.calendar.chosen());
  return c;
}
// test_control.py proves that the desk asks for this as soon as a copy changes.
test("7. a withdrawn calendar goes on the next answer", () => {
  const c = agenda();
  c.calendar.refresh();
  c.reply(204);
  assert.ok(!c.calendar.chosen());
});
test("7. a forbidden session clears its copy immediately", () => {
  const c = agenda();
  c.intervals[0].fn();
  c.reply(403);
  assert.ok(!c.calendar.chosen());
});
function clock() {
  const c = desk();
  run(c,"views.js");
  Object.assign(c.el("view"),{clientWidth:600,clientHeight:800});
  c.knownView = c.shown.view = c.state.view = "clock";
  c.retryPapers = () => {};
  c.state.quote = "mine";
  c.state.myQuotes = [{text:"old"}];
  c.quoteToday = () => c.state.myQuotes[0]?.text || "";
  c.paintView = () => c.painted = c.viewTimer() || c.quoteToday();
  c.secondsLeft = () => 300;
  return c;
}
test("8. reset immediately removes a completed label", () => {
  const c = clock();
  c.state.end = 10;
  c.renderView();
  c.state.end = c.state.left = 0;
  c.now = () => new Date(today+"T00:01:00Z");
  c.renderView();
  assert.equal(c.painted,"Focus done");
  c.state.left = 300;
  c.state.rest = true;
  c.renderView();
  assert.equal(c.painted,"old");
  assert.equal(c.viewTimer(),"");
});
test("9. both quoted clocks repaint within a minute on replacement and removal", () => {
  for (const view of ["clock","analogue"]) {
    const c = clock();
    c.knownView = c.shown.view = c.state.view = view;
    c.renderView();
    c.state.myQuotes = [{text:"new"}];
    c.renderView();
    assert.equal(c.painted,"new");
    c.state.myQuotes = [];
    c.renderView();
    assert.equal(c.painted,"");
  }
});
test("a managed pause keeps the pair and hides sync actions at once", () => {
  const c = desk();
  run(c,web+"peer.js");
  c.deskPair = () => ({leave(){}});
  const peer = c.deskPeer((body,done)=>{ c.reply = done; },()=>null,()=>false,undefined,()=>{});
  c.el("peerSync").onclick();
  c.reply(200,{peer:"connected",pair:true});
  peer.show("managed");
  assert.match(c.el("peerWords").textContent,/Turned off by your organisation/);
  for (const id of ["peerPair","peerUnpair","peerNow","peerPicture"]) {
    assert.equal(c.el(id).style.display,"none",id);
  }
  c.reply(200,{peer:"connected",pair:true});
  assert.equal(c.el("peerNow").style.display,"");
  assert.equal(c.el("peerUnpair").style.display,"");
});
test("the second tap to unpair counts only while its warning is shown", () => {
  for (const leave of [c=>c.peer.show("away"), c=>c.requests.at(-1).done(200,{peer:"away",pair:true})]) {
    const c = desk();
    run(c,web+"peer.js");
    c.requests = [];
    let unpaired = 0;
    c.deskPair = () => ({leave(){},open(){},unpair(){unpaired++;}});
    c.peer = c.deskPeer((body,done)=>c.requests.push({body,done}),()=>null,()=>false,undefined,()=>{});
    c.peer.show("connected");
    c.el("peerSync").onclick();
    const part = c.el("peerUnpair");
    part.onclick();
    assert.equal(part.textContent,"Unpair now");
    leave(c);
    assert.equal(part.textContent,"Unpair this Kindle");
    assert.doesNotMatch(c.el("peerTold").textContent,/Tap again/);
    part.onclick();
    assert.equal(unpaired,0);
    part.onclick();
    assert.equal(unpaired,1);
  }
});
test("10. manual sync supersedes panel status", () => {
  const c = peer();
  c.el("peerNow").onclick();
  c.requests.find(r=>r.body==="now").done(200,{peer:"connected",done:true});
  c.requests[0].done(200,{peer:"away"});
  assert.equal(c.el("peerSync").textContent,"Mac connected");
  assert.match(c.el("peerTold").textContent,/^Synced/);
});

function refusedCopy() {
  const c = desk();
  c.readerDesk = {};
  c.clearSources = () => {};
  run(c, web+"delivery.js");
  c.version = "2";
  c.savedRevision = c.deskDelivery((route,token,action,done) => c.reply = done, "token", () => c.version);
  c.summary = c.el("delivery").children[2];
  c.refusal = {mode:"manual",backup:true,pending:"2",confirmed:"",refused:true};
  c.reply(200,c.refusal);
  assert.match(c.summary.textContent,/Saved here .*could not read this backup.*choose an older look here/);
  return c;
}

test("a saved older look replaces the cached refusal with pending guidance", () => {
  const c = refusedCopy();
  c.version = "3";
  c.savedRevision("3");
  assert.match(c.summary.textContent,/Backup pending .*Revision 3.*Tap Sync now/);
  c.el("connect").onclick();
  c.reply(200,{mode:"manual",backup:true,pending:"",confirmed:"3"});
  assert.equal(c.summary.textContent,"Mac copy verified · Revision 3");
});

test("a late status for an older backup cannot label the current edit", () => {
  const c = refusedCopy();
  c.el("connect").onclick();
  c.version = "3";
  c.savedRevision("3");
  c.reply(200,c.refusal);
  assert.match(c.summary.textContent,/Backup pending .*Revision 3/);
});

test("a rebase that needs no further save retires the refusal", () => {
  const c = refusedCopy();
  Object.assign(c,{sending:{before:"{}",ops:[]},queue:[],token:"token",say(){},pump(){},
    rebaseEdits:()=>[],send:(route,token,body,done)=>done(200,{state:c.state,revision:"3",sequence:"2"})});
  run(c,web+"offline.js","function rebase()", "function transmit()");
  c.rebase();
  assert.match(c.summary.textContent,/Backup pending .*Revision 3/);
});

function openPlan(c, requests) {
  Object.assign(c, {
    blockedSave: false, location: {hash:"#grant"}, history: {replaceState() {}},
    XMLHttpRequest: class {
      open(method, path) { this.path = path; }
      setRequestHeader() {}
      send(body) { this.body = body; requests.push(this); }
      reply(status, data) { this.status = status; this.responseText = JSON.stringify(data); this.onloadend(); }
    },
    deskGuard(bridge) { bridge.trusted = () => 0; },
    deskPeer: () => ({draw() {}})
  });
  run(c,web+"offline.js");
  requests.shift().reply(200,{state:c.state,token:"token",display:"key",revision:"1",prefix:"p",sequence:"0"});
  run(c,"desk.js","function save(","function offset(");
  run(c,"desk.js","var planDay","function week()");
  c.plan();
}

test("1. a reopened plan saves displaced words before sending the merged command", () => {
  for (const retype of [false, true]) {
    const c = desk(), requests = [];
    c.state.tomorrow = {date: tomorrow, tasks: ["remote","second","C","D"]};
    c.state.drafts = {plan: {day:today,notes:"old",was:"old",
      tasks:["local","B","C","D"],wasTasks:["A","B","C","D"]}};
    openPlan(c, requests);
    const input = c.el("next").children[0];
    if (retype) {
      input.value = "A";
      c.el("journal").oninput({target:input});
    }
    c.commitPlan(true);
    assert.equal(requests[0].path,"/v2/kept");
    assert.deepEqual(JSON.parse(requests[0].body), {kind:"priority",day:tomorrow,text:retype?"remote":"local"});
    assert.equal(requests.length,1);
    requests.shift().reply(204);
    const ops = JSON.parse(requests[0].body).args;
    assert.deepEqual(ops.find(x=>x.kind==="PlanTomorrow"),{
      kind:"PlanTomorrow",value:{date:tomorrow,tasks:[retype?"A":"remote","second","C","D"]}});
    assert.ok(ops.some(x=>x.kind==="DiscardDraft"));
  }
});

test("7. session revocation wins against a delayed calendar reply", () => {
  const c = agenda();
  c.intervals[0].fn();
  c.el("agendaDays").textContent = "Secret";
  c.el("agenda").textContent = "Secret";
  c.calendar.revoke();
  c.reply(200,{calendars:[{id:"one"}],events:[]});
  assert.ok(!c.calendar.chosen());
  assert.equal(c.el("agendaDays").textContent,"");
  assert.doesNotMatch(c.el("agenda").textContent,/Secret/);
});

test("legacy plan draft with text identical to today is lost on save", () => {
  for (const [day,text] of [[today,"Study"], [today,""], ["2026-12-22","Study"]]) {
    const c = desk(), requests = [];
    c.state.tasks[0] = text;
    c.state.tomorrow = {date:tomorrow, tasks:["Read","B","C","D"]};
    c.state.drafts = {plan:{day,notes:"old",tasks:[text,"B","C","D"]}};
    openPlan(c, requests);
    assert.equal(c.el("next").children[0].value, text);
    c.commitPlan(true);
    assert.equal(requests[0].path, "/v2/kept");
    assert.deepEqual(JSON.parse(requests[0].body), {kind:"priority",day:tomorrow,text:"Read"});
    requests.shift().reply(204);
    const ops = JSON.parse(requests[0].body).args;
    assert.equal(ops.find(op => op.kind === "PlanTomorrow").value.tasks[0], text);
    assert.ok(ops.some(op => op.kind === "DiscardDraft"));
  }
});

test("a change for today must not displace an explicit edit for tomorrow", () => {
  const c = desk(), old = c.state, fresh = {...old,tasks:["Today only","New","C","D"]};
  const [op] = c.rebaseEdits([{kind:"PlanTomorrow",value:{date:tomorrow,tasks:["Tomorrow only","B","C","D"]}}], old, fresh);
  assert.deepEqual([...op.value.tasks], ["Tomorrow only","New","C","D"]);
  assert.equal(op.cuts, undefined);

  const requests = [];
  openPlan(c, requests);
  const input = c.el("next").children[0];
  input.value = "Tomorrow only";
  c.el("journal").oninput({target:input});
  c.state.tasks = fresh.tasks;
  c.save();
  const save = requests.shift();
  save.reply(200, {...JSON.parse(save.body), revision:"2"});
  c.commitPlan(true);
  assert.equal(requests[0].path, "/v2/commands");
  assert.deepEqual(JSON.parse(requests[0].body).args.find(x=>x.kind==="PlanTomorrow").value.tasks,
    ["Tomorrow only","New","C","D"]);
});

test("7. a slow answer withdraws the old calendar within two seconds", () => {
  const c = agenda(), pending = [];
  c.setTimeout = (fn,ms) => { pending.push({fn,ms}); return pending.length; };
  c.el("agendaDays").textContent = "Secret";
  c.calendar.refresh(true);
  assert.equal(c.calendar.chosen(),true);
  assert.equal(pending[0].ms,2000);
  pending[0].fn();
  assert.equal(c.calendar.chosen(),false);
  assert.equal(c.el("agendaDays").textContent,"");
  c.reply(200,{calendars:[{id:"two"}],events:[]});
  assert.equal(c.calendar.chosen(),true);
});
test("a failed refresh after /changes must not keep a superseded title", () => {
  const c = agenda(), pending = [], delays = [];
  c.setTimeout = (fn,ms) => { pending.push(fn); delays.push(ms); return pending.length; };
  c.el("agendaDays").textContent = c.el("agenda").textContent = "Secret";
  c.calendar.refresh();
  const old = c.reply;
  const source = fs.readFileSync(web+"offline.js","utf8");
  c.send = (route,token,body,done) => { c.news = done; return {}; };
  vm.runInContext(`var readerDesk={agenda:calendar}, listener, heard, ended, closing, closed, ready=true,
    token, latest, version="1", peer="", calendars="0", sending, misses;
    function hear(){} function showPeer(){} function pull(){} function askKept(){}
    ` + source.slice(source.indexOf("function listen()"),source.indexOf("function revive()")), c);
  c.listen();
  c.news(200,{revision:"1",agenda:"1"});
  // The page keeps the old copy for two seconds at most, so the screen of the
  // reader does not flash each time the Mac sends news.
  assert.equal(c.calendar.chosen(),true);
  assert.equal(delays.shift(),2000);
  pending.shift();
  old(200,{calendars:[{id:"one"}],events:[]});
  c.reply(503);
  assert.equal(c.calendar.chosen(),false);
  assert.equal(c.el("agendaDays").textContent,"");
  assert.doesNotMatch(c.el("agenda").textContent,/Secret/);
  for (let n=0;n<8;n++) {
    assert.equal(pending.length,1);
    assert.ok(delays[n]>0 && delays[n]<=60000);
    if (n>0 && n<4) assert.ok(delays[n]>delays[n-1]);
    pending.shift()();
    c.reply(n===7 ? 204 : 503);
  }
  const last = c.reply;
  c.news(200,{revision:"1",agenda:"1"});
  assert.equal(c.reply,last);
  assert.equal(pending.length,0);
});

test("captures save offline, tick and fill only an empty priority", () => {
  const c = desk();
  c.state.tasks[2] = "";
  c.newEventID = () => "a".repeat(32);
  c.rows = () => {};
  c.pad = n => String(n).padStart(2,"0");
  const saves = [];
  let old = JSON.parse(JSON.stringify(c.state));
  c.save = () => {
    saves.push(...c.deskEdits(old,c.state));
    old = JSON.parse(JSON.stringify(c.state));
  };
  run(c,"now.js");
  run(c,web+"notes.js");
  c.setupCaptures();
  c.el("capture").onclick();
  c.el("thought").value = "Read optics";
  c.el("captureForm").onsubmit({preventDefault(){}});
  assert.equal(saves[0].kind,"AddCapture");
  const id = saves[0].value.id;
  assert.equal(saves.length,1);
  assert.equal(c.state.captures.find(row=>row.id===id).text,"Read optics");
  assert.equal(c.el("thought").value,"");
  c.el("captureList").children[0].onclick();
  assert.equal(saves[1].kind,"DoneCapture");
  assert.equal(c.state.captures.find(row=>row.id===id).done,true);
  c.el("captureList").children = [];
  c.newEventID = () => "b".repeat(32);
  c.el("thought").value = "Review optics";
  c.el("captureForm").onsubmit({preventDefault(){}});
  c.el("captureList").children[1].onclick();
  assert.deepEqual(c.state.tasks,["A","B","Review optics","D"]);
  assert.equal(c.state.captures.find(row=>row.id===id).done,true);
  assert.equal(c.state.captures.find(row=>row.id==="b".repeat(32)).done,true);
  assert.equal(c.state.captures.find(row=>row.id===id).text,"Read optics");
});
test("a pinned note never turns markup into executable HTML", () => {
  const c = desk();
  run(c,"now.js");
  run(c,web+"notes.js");
  const target = c.el("pinText");
  const elements = [];
  c.document.createElement = tag => {
    const x = {tag,set innerHTML(value){throw Error(value);}};
    elements.push(x);
    return x;
  };
  c.renderPin(target,"# <img src=x>\n- [x] Read\n- [ ] <script>\n- Salt");
  assert.equal(elements[0].tag,"h2");
  assert.equal(elements[0].textContent,"<img src=x>");
  assert.match(elements.map(x=>x.textContent).join(" "),/✓ Read.*□ <script>.*Salt/s);
  assert.ok(elements.every(x=>!x.onclick));
});
test("a queued review follows the pinned card when its text changes", () => {
  const c=desk(), old={...c.state,extra:[["Optics","What","Old"]],cardSources:{a:0}};
  const fresh={...old,extra:[["Mine","Other","Text"],["Optics","Which","New"]],cardSources:{a:1}};
  const ops=c.rebaseEdits([{kind:"GradeCard",name:"7",value:{days:2,due:123}}],old,fresh);
  assert.equal(ops[0].name,"8");
});
test("a capture promotion never replaces an incoming priority", () => {
  const c=desk(), old={...c.state,tasks:["","B","C","D"]};
  const fresh={...old,tasks:["New","B","C","D"]};
  const ops=c.rebaseEdits([{kind:"SetPriority",index:0,day:today,value:"Mine"},
    {kind:"DoneCapture",name:"id"}],old,fresh);
  assert.ok(!ops || !ops.some(op=>op.kind==="SetPriority" && !op.cuts));
});

test("a full slot leaves the pending capture open after a refresh", () => {
  const c=desk(), old={...c.state,tasks:["","B","C","D"],captures:[{id:"id",text:"Mine",done:false}]};
  const fresh={...old,tasks:["New","B","C","D"]};
  const ops=c.rebaseEdits([{kind:"SetPriority",index:0,day:today,value:"Mine"},
    {kind:"SetDone",index:0,day:today,value:false},{kind:"DoneCapture",name:"id"}],old,fresh);
  assert.deepEqual(Array.from(ops),[]);
});

test("a full capture list keeps the draft and only makes room from the oldest tick", () => {
  const c = desk(), id = n => n.toString(16).padStart(32,"0");
  c.newEventID = () => id(101);
  c.deskEpoch = () => Date.parse(today);
  c.state.captures = [];
  for (let i=1;i<=100;i++) c.state.captures.push({id:id(i),text:String(i),at:101-i,done:false});
  const row=n=>c.state.captures.find(item=>item.id===id(n));
  const input = c.el("thought");
  input.value = "Keep my words";
  c.state.drafts = {park:{text:input.value}};
  run(c,"now.js");
  run(c, web+"notes.js");
  c.setupCaptures();
  const submit = () => c.el("captureForm").onsubmit({preventDefault(){}});
  submit();
  assert.equal(input.value,"Keep my words");
  assert.equal(c.state.drafts.park.text,input.value);
  assert.equal(c.el("captureHint").textContent,"Your list is full. Tick some off first.");
  row(15).done = row(96).done = true;
  submit();
  assert.equal(c.state.captures.length,100);
  assert.ok(!row(96) && row(15) && row(100));
  assert.deepEqual({...row(101)},{id:id(101),text:"Keep my words",at:Date.parse(today),done:false});
});

test("a list filled while saving returns the thought to the box and draft", () => {
  const c=desk();
  run(c,"now.js");
  run(c,web+"notes.js");
  const fresh={...c.state,captures:[]};
  for(let i=0;i<100;i++) fresh.captures[i]={text:String(i),id:String(i),at:i+1,done:false};
  const batch=[{kind:"AddCapture",value:{id:"mine",at:101,text:"Keep this",done:false}},
    {kind:"DiscardDraft",name:"park"}];
  c.el("thought").value="";
  c.el("capturePanel").style.display="block";
  const park={};
  const result=c.rebaseEdits(batch,c.state,fresh,park);
  c.returnThought(park.returned);
  assert.equal(c.el("thought").value,"Keep this");
  assert.equal(c.el("captureHint").textContent,"Your list is full. Tick some off first.");
  assert.deepEqual(JSON.parse(JSON.stringify(result)),[{kind:"SaveDraft",name:"park",value:{text:"Keep this"}}]);
  c.el("thought").value="A later thought";
  assert.equal(c.rebaseEdits(batch,c.state,{...fresh,drafts:{park:{text:"A later thought"}}}),null);
  assert.equal(c.el("thought").value,"A later thought");
});

test("a completed thought stays ticked on the page and in edits", () => {
  const c = desk();
  run(c,"now.js");
  run(c, web+"notes.js");
  c.state.captures = [{id:"id",text:"Delivered", done:true}];
  c.drawCaptures();
  const row = c.el("captureList").children[0];
  assert.equal(typeof row.onclick, "function"); // It can be put back.
  const edits = c.deskEdits(c.state, {...c.state,captures:[{id:"id",text:"Delivered",done:false}]});
  assert.ok(!edits.some(op => op.kind === "DoneCapture"));
  const pending = [{kind:"DoneCapture",name:"id",value:false}];
  assert.equal(c.rebaseEdits(pending,c.state,c.state).length,0);
});

test("the Mac status shows a notes problem and clears it after recovery", () => {
  const c = desk();
  c.document.body.hasAttribute = name => name === "data-native-mac";
  run(c, web+"peer.js");
  const peer = c.deskPeer((body,done) => { c.reply = done; },()=>null,()=>false);
  const problem = "Choose a folder and notes you can write to.";
  peer.show("connected",problem);
  assert.match(c.el("peerSync").textContent,/notes/i);
  c.el("peerSync").onclick();
  c.reply(200,{peer:"connected",notesProblem:problem});
  assert.match(c.el("peerWords").textContent,/connected/);
  assert.equal(c.el("peerNotes").textContent,problem);
  peer.show("connected","");
  assert.equal(c.el("peerSync").textContent,"Kindle connected");
  assert.equal(c.el("peerNotes").style.display,"none");
});

test("full thought lists still allow sync and the panel explains how to resume",()=>{
  const c=peer();
  c.peer.show("captures");
  assert.equal(c.el("peerWords").textContent,"Your thought lists are full. Tick some off on either device.");
  assert.notEqual(c.el("peerPicture").style.display,"none");
  c.el("peerNow").onclick();
  c.requests.find(r=>r.body==="now").done(200,{peer:"captures",done:true});
  assert.doesNotMatch(c.el("peerTold").textContent,/both desks are the same/i);
  c.peer.show("connected");
  assert.doesNotMatch(c.el("peerWords").textContent,/full/);
});

test("a failed save in Capture leaves the thought open and the priority untouched",()=>{
  const c=desk();
  run(c,"now.js");
  run(c,web+"notes.js");
  c.state.captures=[{id:"a".repeat(32),text:"Read",done:false,at:1}];
  c.state.tasks[1]="";
  c.save=()=>false;
  c.rows=()=>{};
  c.drawCaptures();
  const [tick,place]=c.el("captureList").children;
  tick.onclick();
  assert.equal(c.state.captures[0].done,false);
  place.onclick();
  assert.equal(c.state.captures[0].done,false);
  assert.equal(c.state.tasks[1],"");
  assert.match(c.el("captureHint").textContent,/Could not save/);
});

test("USB start requires a tap and a lost desk only offers Exit", () => {
  for (const reason of ["first","lost"]) {
    const c = desk(), calls = [];
    Object.assign(c,{send(...args){calls.push(args);},say(){},exit(){},displayKey:""});
    run(c,web+"offline.js","function recovery(view)", "function begin(code");
    c.recovery({recovery:{Reason:reason},display:"grant"});
    const buttons=c.el("recovery").children.filter(x=>x.onclick);
    assert.equal(calls.length,0);
    assert.deepEqual(buttons.map(x=>x.textContent),reason==="first"?["Start a new desk","Exit"]:["Exit"]);
    if(reason==="first") {
      buttons[0].onclick();
      assert.deepEqual(calls[0].slice(0,3),["start","grant",""]);
    } else assert.match(c.el("recovery").children[1].textContent,/saved desk is missing/);
  }
});

test("USB sync offers a report without pairing and a previous version", () => {
  const c=desk(), calls=[];
  run(c,web+"peer.js");
  c.deskPeer((body,done)=>calls.push({body,done}),()=>null,()=>false,{usb:true,previous:true});
  c.el("peerSync").onclick();
  assert.equal(c.el("peerReport").textContent,"Save report");
  c.el("peerReport").onclick();
  assert.equal(calls.at(-1).body,"report");
  calls.at(-1).done(204);
  assert.match(c.el("peerTold").textContent,/saved/i);
  assert.equal(c.el("peerBack").textContent,"Go back");
  c.el("peerBack").onclick();
  assert.equal(calls.at(-1).body,"back");
});

test("a desk without a timer add on has no branded instructions", () => {
  assert.doesNotMatch(fs.readFileSync("index.html","utf8"),/kitestring/i);
  for(const file of ["README.md","docs/CLI.md","mac/README.md","kindle/README.md"])
    assert.doesNotMatch(fs.readFileSync(file,"utf8"),/kitestring/i);
  const c=desk();
  run(c,"sync.js");
  c.showFeeds(null,null,"");
  assert.doesNotMatch(c.el("timerInfo").textContent,/kitestring/i);
});

test("USB recovery can select the newer program without editing a desk", () => {
  for (const previous of [false,true]) for (const reason of ["storage","display","lost","both","first"]) {
    const c=desk(), calls=[];
    Object.assign(c,{send(...args){calls.push(args);},say(){},exit(){},displayKey:""});
    run(c,web+"offline.js","function recovery(view)", "function begin(code");
    c.recovery({recovery:{Reason:reason},display:"grant",previous});
    const items=c.el("recovery").children;
    const text=items.map(x=>x.textContent).join(" ");
    if (reason==="both") {
      assert.match(text,/pixel-data\/desk/);
      assert.match(text,/pixel-offline\/desk/);
      assert.match(text,/neither was changed/i);
      assert.doesNotMatch(text,/Start a new desk/);
    }
    if (reason==="first") assert.ok(text.includes("Had a desk before? Exit and check your backup."));
    const newer=items.find(x=>x.textContent==="Use the newer version");
    assert.equal(calls.length,0);
    if (!previous) { assert.equal(newer,undefined); continue; }
    assert.ok(newer);
    newer.onclick();
    assert.deepEqual(calls[0].slice(0,3),["newer","grant",""]);
    calls[0][3](204);
    assert.match(newer.textContent,/open/i);
  }
});
