const test = require("node:test"), assert = require("node:assert/strict");
const vm = require("node:vm"), fs = require("node:fs");
function panel(mac, options={}) {
  function node(tag) {
    return {tag, children:[], style:{}, value:"", appendChild(x){this.children.push(x);return x;},
      setAttribute(k,v){this[k]=v;}, set textContent(t){this.children=[];this.text=t;},
      set innerHTML(t){throw Error("HTML");}};
  }
  const nodes={}, el=id=>nodes[id]||(nodes[id]=node("div")), calls=[];
  const back=node("button"), messages=[];
  back.textContent="‹ Back to desk";
  el("panel").querySelector=()=>back;
  const window={deskLook:mac?{}:null,scrollTo(){}};
  if(options.bridge)window.webkit={messageHandlers:{notesFolder:{postMessage:q=>messages.push(q)}}};
  const c=vm.createContext({screenText:x=>x,el,window, document:{createElement:node,createElementNS:(ns,t)=>node(t)}, page(){}, deskEpoch:()=>1000000});
  vm.runInContext(fs.readFileSync("kindle/offline/web/connectors.js","utf8"),c);
  c.setupConnectors((q,done)=>{
    calls.push(q);
    if(options.hold)return;
    const list=options.rows||[{id:"todoist",name:"Todoist",status:"off",about:"Choose tasks.",canRemove:true,share:"Ticks go to Todoist."},
      {id:"notes",name:"<Notes>",status:"connected",items:[{id:"a",name:"<script>"}]}];
    done(200,{mac,managed:options.managed,connectors:list,connector:q.action==="suggest"?{suggestion:options.suggestion}:list.find(x=>x.id===q.id)});
  });
  el("openConnectors").onclick();
  const all=()=>[el("connectorPanel")].flatMap(function walk(n){return [n,...n.children.flatMap(walk)]});
  return {all,calls,back,messages,window,find:t=>all().find(x=>x.text===t)};
}
test("reader has no connector controls",()=>{
 const p=panel(false);assert.ok(p.find("Connect these from the Mac app"));assert.ok(p.find("<Notes>"));
 assert.equal(p.all().some(x=>x.tag==="button"||x.tag==="input"),false);
});
test("connected first, search, disclosure and private token",()=>{
 const p=panel(true);const rows=p.all().map(x=>x.text);
 assert.ok(rows.indexOf("<Notes>")<rows.indexOf("Todoist"));
 const search=p.all().find(x=>x.tag==="input");search.value="todo";search.oninput();
 assert.equal(p.find("<Notes>"),undefined);
 p.find("Connect").onclick();assert.ok(p.find("What you connect also reaches your paired Kindle."));
 assert.equal(p.all().filter(x=>x.tag==="tr").length,2);
 assert.equal(p.calls.some(q=>q.action==="add"),false);
 const box=p.all().find(x=>x.type==="password");box.value="secret";p.find("Connect").onclick();
 assert.equal(p.calls.at(-1).secret,"secret");assert.equal(box.value,"");
});

test("details are fetched on demand",()=>{
 const p=panel(true);
 p.find("Manage").onclick();
 assert.equal(p.calls.at(-1).action,"show");
 assert.ok(p.find("<script>"));
});

test("all nine names appear before the reply on either device",()=>{
 for(const mac of [false,true]){
  const p=panel(mac,{hold:true});
  assert.equal(p.all().filter(n=>n.className==="connectorRow").length,9);
  assert.ok(p.find("Notion"));assert.ok(p.find("Calendars on this Mac"));
 }
});
test("no available heading on an empty reader and counts stay visible",()=>{
 const p=panel(false,{rows:[{id:"ics",name:"Calendar link",status:"off",notice:"1 event could not be read"}]});
 assert.equal(p.find("Available"),undefined);
 assert.ok(p.find("1 event could not be read"));
});
test("one back control, purpose and leftover key",()=>{
 const p=panel(true);
 assert.ok(p.find("Choose tasks."));
 p.find("Connect").onclick();
 assert.ok(p.find("Disconnect"));
 assert.equal(p.back.text,"‹ Connectors");
 assert.equal(p.find("‹ Connectors"),undefined);
 p.back.onclick();assert.equal(p.back.text,"‹ Back to desk");
});
test("folder selection is explicit and stale replies do nothing",()=>{
 const p=panel(true,{bridge:true,rows:[{id:"notes",name:"Markdown",status:"off",suggestion:"/Users/a/Study",path:"~/Study"}]});
 p.find("Connect").onclick();
 assert.ok(p.find("Study"));assert.ok(p.find("~/Study"));
 assert.equal(p.all().some(n=>n.tag==="input"),false);
 p.find("Choose folder").onclick();
 assert.equal(p.messages.length,1);
 p.window.notesFolderChosen(p.messages[0].request,"/Users/a/Chosen","~/Chosen");
 assert.ok(p.find("Chosen"));assert.ok(p.find("~/Chosen"));
 assert.equal(p.calls.at(-1).action,"show");
 p.find("Connect").onclick();
 assert.equal(p.calls.at(-1).folder,"/Users/a/Chosen");
 p.back.onclick();
 p.window.notesFolderChosen(p.messages[0].request,"/old","/old");
 assert.equal(p.find("old"),undefined);
});

test("only Choose folder requests a suggestion and it does not link the folder",()=>{
 const p=panel(true,{bridge:true,rows:[{id:"notes",name:"Markdown",status:"off"}],
   suggestion:"/Users/a/Study"});
 p.find("Connect").onclick();
 assert.deepEqual(p.calls.map(q=>q.action),["list","show"]);
 assert.equal(p.messages.length,0);
 assert.equal(p.find("Connect").disabled,true);
 p.find("Choose folder").onclick();
 assert.equal(p.calls.at(-1).action,"suggest");
 assert.equal(p.messages[0].folder,"/Users/a/Study");
 assert.equal(p.find("Connect").disabled,true);
 p.window.notesFolderChosen(p.messages[0].request,"/Users/a/Study","~/Study");
 assert.ok(p.find("Study"));assert.ok(p.find("~/Study"));
 assert.equal(p.find("Connect").disabled,false);
});

test("revoked calendar access offers a new request",()=>{
 const p=panel(true,{rows:[{id:"calendars",name:"Calendars",enabled:true,status:"needs attention"}]});
 p.find("Fix").onclick();
 p.find("Allow access").onclick();
 assert.equal(p.calls.at(-1).action,"add");
});

test("enabled calendars awaiting a first answer offer Allow access",()=>{
 const notice="Allow access on your Mac, then choose Check now.";
 const p=panel(true,{rows:[{id:"calendars",name:"Calendars",enabled:true,status:"off",notice}]});
 p.find("Connect").onclick();
 assert.ok(p.find(notice));
 assert.ok(p.find("Check now") && p.find("Disconnect"));
 assert.equal(p.find("Connect"),undefined);
 assert.deepEqual(p.calls.map(q=>q.action),["list","show"]);
 assert.ok(p.find("Allow access"));
 p.find("Allow access").onclick();
 assert.equal(p.calls.at(-1).id,"calendars");
 assert.equal(p.calls.at(-1).action,"add");
});

test("managed rows give the reason and have no action",()=>{
 const status="Turned off by your organisation", managed="The managed settings cannot be trusted.";
 for (const mac of [true,false]) {
  const p=panel(mac,{managed,rows:[{id:"notes",name:"Markdown",status}]});
  assert.ok(p.find(status));
  assert.ok(p.find(managed));
  assert.equal(p.all().some(x=>x.tag==="button"),false);
 }
});
