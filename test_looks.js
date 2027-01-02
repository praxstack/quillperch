// Exercise the shared page without a browser or device.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs"), vm = require("node:vm");
const source = fs.readFileSync("desk.js", "utf8");
test("the theme picker offers every illustrated desks", () => {
  const list = vm.runInNewContext(source.slice(source.indexOf("var themes ="), source.indexOf("try {", source.indexOf("var themes ="))) + "themes");
  assert.deepEqual(Object.fromEntries(list.map(([k,v])=>[k,v])), {
    quiet:"Japanese clock", press:"Vintage newspaper", clean:"Productivity",
    pixel:"Pixel companion", auto:"Day cycle", shelf:"Bookshelf", type:"Typewriter",
    blueprint:"Blueprint", botanical:"Botanical", month:"Month poster"
  });
});

test("one keyboard, one timer and the original buttons after repeated changes", () => {
  const nodes = {};
  let moves = 0;
  function make(id, parent) {
    const n = nodes[id] = {id, children:[],
      get nextSibling() {const a=this.parentNode.children; return a[a.indexOf(this)+1] || null;},
      insertBefore(child, before) {
        moves++;
        if (child.parentNode) {
          const a = child.parentNode.children;
          a.splice(a.indexOf(child),1);
        }
        child.parentNode=this;
        assert.ok(!before || this.children.includes(before));
        this.children.splice(before?this.children.indexOf(before):this.children.length,0,child);
      },
      appendChild(child){this.insertBefore(child,null);},
      querySelector(tag){return nodes[tag];}
    };
    if(parent) nodes[parent].appendChild(n);
  }
  make("header"); make("home");
  for (const [parent, ids] of Object.entries({
    header:"theme faces display date",home:"hero work nav feed",hero:"timeCard pet clock message",
    work:"priorities focus",priorities:"h2 rows edit",focus:"counter controls",
    counter:"focusAction remaining mode",controls:"start preset",nav:"due planning minutes",feed:"agenda"
  })) for (const id of ids.split(" ")) make(id,parent);
  const el=id=>nodes[id], tree=()=>Object.values(nodes).map(n=>n.children.map(x=>x.id));
  const original=tree(), c=vm.createContext({el,document:{querySelector:el,body:{},addEventListener(){}}});
  vm.runInContext(fs.readFileSync("faces.js","utf8"),c);
  for (const theme of ["shelf","type","blueprint","botanical","month","shelf","type"]) {
    c.arrangeTheme(theme);
    assert.equal(el("date").parentNode,el("timeCard"));
    assert.equal(el("counter").parentNode,el(theme==="type"?"focus":"hero"));
    assert.equal(el("start").parentNode,el(theme==="type"?"nav":"controls"));
    if(theme==="type") assert.deepEqual(el("nav").children.map(b=>b.id),["start","due","planning","minutes","faces","theme"]);
    const before=moves;
    c.arrangeTheme(theme);
    assert.equal(moves,before);
  }
  c.arrangeTheme("press");
  assert.deepEqual(tree(),original);
});

test("Start on the keyboard still rejects a tap from the previous day", () => {
  const events = {}, frame={addEventListener(k, fn){events[k]=fn;}};
  const nav={tagName:"NAV",parentNode:frame};
  const c=vm.createContext({
    document:{getElementById:()=>frame,addEventListener(){}},
    Date:class extends Date{static now(){return Date.parse("2026-12-24T00:00Z");}},
    performance:{now:()=>0},utcShift:0,clockDelta:0,day:()=>"2026-12-24",
    state:{theme:"type"},tick(){c.state.day=c.day();}
  });
  vm.runInContext(fs.readFileSync("kindle/offline/web/guard.js","utf8"),c);
  c.deskGuard({});
  for (const id of ["theme","start"]) {
    c.state.day="2026-12-23";
    let prevented=false;
    events.click({type:"click",target:{parentNode:{id,parentNode:nav}},
      preventDefault(){prevented=true;},stopImmediatePropagation(){}});
    assert.equal(prevented,id==="start");
  }
});

test("finished priorities keep the exact words in a separate inline run", () => {
  const text = "Read <notes> & review " + "W".repeat(38);
  const row = {appendChild(child){this.lastChild=child;},setAttribute(){}};
  const element = () => ({setAttribute(){},appendChild(child){return this.firstChild=child;}});
  const c = {el:()=>({}), node:()=>row, screenText:text=>text, document:{createElement:element},
    state:{tasks:[text],done:[true]}};
  vm.runInNewContext(source.slice(source.indexOf("function rows()"), source.indexOf('el("edit").onsubmit'))+"rows()", c);
  assert.equal(row.lastChild.firstChild?.textContent, text);
});

test("the reader leaves out emoji it cannot draw and nothing else", () => {
  const file = fs.readFileSync("kindle/offline/web/compat.js","utf8");
  const c = {window:{}};
  vm.runInNewContext(file.slice(file.indexOf("  var absent ="), file.indexOf('  document.documentElement.setAttribute("data-legacy"')), c);
  for (const [text, shown] of [
    ["⚠️ Cancel","⚠ Cancel"], ["🪳 note","note"], ["hi 🚀","hi"], ["a 🚀 b","a b"], ["a 🚀 🚀 b","a b"],
    ["🚀","(emoji)"], ["✅ Done","✔ Done"], ["❌ no","✖ no"], ["1️⃣ one","1 one"], ["👨‍👩‍👧 family","family"],
    ["👍🏽 ok","ok"], ["🇮🇳 India","India"], ["Study🚀Read","Study Read"], ["yay🎉!","yay!"], ["yay 🎉!","yay!"], ["(🎉 new)","(new)"], ["10 ➖ 2 ➗ 3","10 - 2 ÷ 3"], ["Why ❓ Go❗","Why ? Go!"],
    ["🏴󠁧󠁢󠁥󠁮󠁧󠁿 England","England"], ["❤️‍🔥 love","❤ love"], ["🏃‍♀️ run","run"], ["🧑‍✈️ fly","fly"], ["♀ ✈ kept","♀ ✈ kept"],
    ["one\n🚀 two 🚀\nthree","one\ntwo\nthree"],
    ["क्‍ष नमस्ते","क्‍ष नमस्ते"], ["𠮷野家","𠮷野家"], ["⭐ “plain” — text …","⭐ “plain” — text …"], ["",""],
    // A space that was typed before a mark stays, and every closing mark counts.
    ["Quoi 🚀 ?","Quoi ?"], ["say “hi 🎉”","say “hi”"], ['say "hi 🎉"','say "hi"'], ['"🚀 new"','"new"'], ['say "hi" 🚀 now','say "hi" now'], ['go 🚀 "now"','go "now"'],
    // A straight quote opens or closes, as the letters around it show.
    ['"OK"🚀 next','"OK" next'], ['go 🚀"now"','go "now"'], ["rock 'n'🚀 roll","rock 'n' roll"], ["Ravi🚀's","Ravi's"], ["Ravi 🚀's","Ravi's"], ["don'🚀t","don't"],
    ['"ठीक 👍"।','"ठीक"।'], ['"hi🚀"—then','"hi"—then'], [`go 🚀"'hi' now"`,`go "'hi' now"`], [`"'🚀 hi'"`,`"'hi'"`], ["go 🚀'now'","go 'now'"], ['say "🚀 hi"','say "hi"'], ['"hi 🎉", she said','"hi", she said'],
    ["one 🚀/two","one/two"], ["50 🚀%","50%"], ["नमस्ते 🙏।","नमस्ते।"], ["完成 🎉。","完成。"],
    // The joiner belongs to the word, not to the emoji after it.
    ["ക്\u200d🚀","ക്\u200d"], ["क्\u200d🚀 b","क्\u200d b"],
    ["🐦\u200d⬛ bird","bird"], ["🙂\u200d↔️ no","no"], ["🏃\u200d➡️ run","run"], ["a → b ⬛","a → b ⬛"],
  ]) assert.equal(c.window.deskPlain(text), shown);
});

test("screens that repeat someone's words use the reader's rule", () => {
  for (const [name, uses] of [["commands",2],["connectors",1],["guard",1],["agenda",1],["notes",1]]) {
    const code = fs.readFileSync(`kindle/offline/web/${name}.js`,"utf8");
    assert.equal(code.match(/textContent = screenText\(/g)?.length, uses, name);
    assert.doesNotMatch(code, /textContent = (text|words|detail|value);/, name);
  }
});

// Too many words for roomy rows.
const busy = {title:"W".repeat(110)};

function illustrated(t) {
  t.mock.timers.enable({apis:["setTimeout"]});
  const events = {}, attrs = {}, writes = [];
  const nodes = {}, el = id=>nodes[id] ||= {textContent:"", style:{}, offsetHeight:56, getAttribute(){}, setAttribute(){}};
  const body = {hasAttribute:k=>k in attrs,getAttribute:k=>attrs[k],setAttribute(k,v){attrs[k]=v;writes.push(k);}};
  const c = vm.createContext({document:{body,addEventListener(k,f){events[k]=f;}},
    el, window:{}, state:{theme:"shelf"}, innerWidth:600, innerHeight:800, setTimeout, clearTimeout});
  // Roomy rows add 60px, and too many words push them past the screen.
  const home = el("home");
  home.offsetTop = 46;
  Object.defineProperty(home, "offsetHeight", {get() {
    const words = el("message").textContent.length + el("agenda").textContent.length;
    return c.closed ? 0 : (c.base || 654) + (words > 110 ? 50 : 0) + el("edit").offsetHeight +
      (attrs["data-room"] === "yes" && !c.short ? 60 : 0);
  }});
  el("edit").offsetHeight = el("storage").offsetHeight = el("deskNotice").offsetHeight = 0;
  vm.runInContext(source.slice(source.indexOf("function put("), source.indexOf("function show(")), c);
  vm.runInContext(fs.readFileSync("faces.js","utf8"), c);
  c.arrangeTheme = ()=>{};
  c.paintArt = ()=>{};
  c.quoteToday = ()=>c.quote;
  const paint = (event, time="12:00")=>{
    el("agenda").textContent = event ? event.title : "";
    c.paintFace(null,time,"",false);
  };
  return {c, events, attrs, writes, paint, advance: ms=>t.mock.timers.tick(ms)};
}

test("roomy rows stay until the page is taller than the screen", t => {
  const {c, attrs, writes, paint} = illustrated(t);
  c.quote = "Read a page.";
  for (const [title, room] of [["Study group","yes"], ["W".repeat(90),"yes"], ["W".repeat(110),"no"], ["Study group","yes"]]) {
    paint({title});
    assert.equal(attrs["data-room"], room, title);
  }
  // The same words keep their answer, so the rows do not change on every tick.
  paint(busy);
  writes.length = 0;
  paint(busy, "12:01");
  assert.deepEqual(writes, []);
  // Wider words of the same length, or a turn, are measured again.
  c.base = 594;
  paint({title:"M".repeat(110)});
  assert.equal(attrs["data-room"], "yes");
  c.base = 654;
  paint(busy);
  assert.equal(attrs["data-room"], "no");
  c.state.rotation = "left";
  c.innerWidth = 900;
  paint(busy);
  assert.equal(attrs["data-room"], "yes");
});

test("the Mac's Kindle layout keeps its rows while the window turns", t => {
  const {c, attrs, paint} = illustrated(t);
  c.quote = "Read a page.";
  attrs["data-layout"] = "kindle";
  c.innerWidth = 800;
  c.innerHeight = 600;
  paint(null);
  assert.equal(attrs["data-room"], "yes");
});

test("a short window, the editor or a closed desk does not cost the roomy rows", t => {
  const {c, attrs, paint} = illustrated(t);
  c.quote = "Read a page.";
  c.short = true;
  c.innerHeight = 500;
  paint(null);
  assert.equal(attrs["data-room"], "yes");
  c.short = false;
  c.innerHeight = 800;
  // Five seconds in the editor, then Cancel.
  c.el("edit").offsetHeight = 106;
  paint(null);
  c.el("edit").offsetHeight = 0;
  paint(null);
  assert.equal(attrs["data-room"], "yes");
  // A closed desk is measured as it opens.
  c.closed = true;
  paint(busy);
  assert.equal(attrs["data-room"], "yes");
  c.closed = false;
  vm.runInContext("illustratedTap.opened()", c);
  assert.equal(attrs["data-room"], "no");
});

test("a short window decides again when it grows", t => {
  const {c, attrs, paint} = illustrated(t);
  c.quote = "Read a page.";
  c.short = true;
  c.state.rotation = "left";
  c.innerHeight = 360;
  paint(busy);
  assert.equal(attrs["data-room"], "yes");
  c.short = false;
  c.innerHeight = 800;
  paint(busy);
  assert.equal(attrs["data-room"], "no");
});

test("a notice at the foot takes its height from the rows until it closes", t => {
  const {c, attrs, paint} = illustrated(t);
  c.quote = "Read a page.";
  paint(null);
  assert.equal(attrs["data-room"], "yes");
  c.el("deskNotice").offsetHeight = 66;
  paint(null);
  assert.equal(attrs["data-room"], "no");
  c.el("deskNotice").offsetHeight = 0;
  paint(null);
  assert.equal(attrs["data-room"], "yes");
});

test("illustrated spacing waits for the last finger and the delayed click", t => {
  const {c, events, attrs, writes, paint, advance} = illustrated(t);
  for (const theme of ["shelf","type","blueprint","botanical","month"]) {
    c.state.theme=theme;
    c.quote="Read a page.";
    paint(null);
    assert.equal(attrs["data-room"],"yes");
    writes.length=0;
    paint(null,"12:01");
    assert.deepEqual(writes,[]);
    events.touchstart({touches:[{},{}]});
    paint(busy);
    events.touchend({touches:[{}]});
    advance(500);
    assert.equal(attrs["data-room"],"yes");
    events.touchend({touches:[]});
    advance(300);
    events.mousedown();
    events.mouseup();
    advance(99);
    assert.equal(attrs["data-room"],"yes");
    advance(1);
    assert.equal(attrs["data-room"],"no");
    c.quote="W".repeat(160);
    paint(null);
    assert.equal(attrs["data-room"],"no");
    events.touchstart({touches:[{}]});
    c.quote="Read a page.";
    paint(null);
    assert.equal(attrs["data-room"],"no");
    events.touchcancel({type:"touchcancel",touches:[]});
    assert.equal(attrs["data-room"],"yes");
    events.mousedown();
    paint(busy);
    assert.equal(attrs["data-room"],"yes");
    events.mouseup();
    advance(0);
    assert.equal(attrs["data-room"],"no");
  }
});

test("quick taps replace earlier deadlines and a lost touchend recovers", t => {
  const {c, events, attrs, paint, advance} = illustrated(t);
  c.quote="Read";
  paint(busy);
  for (let i=0; i<3; i++) {
    events.touchstart({touches:[{}]});
    paint(null);
    advance(100);
    events.touchend({touches:[]});
    advance(100);
  }
  events.touchstart({touches:[{}]});
  advance(500);
  assert.equal(attrs["data-room"],"no");
  advance(10000);
  assert.equal(attrs["data-room"],"yes");
});

test("changing notes and agenda keep their height through a tap", t => {
  const {c, events, paint, advance} = illustrated(t);
  c.quote="Read";
  paint(busy);
  c.put("agenda","Meeting");
  events.touchstart({touches:[{}]});
  c.quote="W".repeat(80);
  paint(null);
  c.put("agenda","Calendar");
  events.touchend({touches:[]});
  advance(300);
  for (const id of ["message","agenda"]) assert.equal(c.el(id).style.height,"56px");
  advance(100);
  for (const id of ["message","agenda"]) assert.ok(!c.el(id).style.height);
  assert.equal(c.el("message").textContent,c.quote);
  assert.equal(c.el("agenda").textContent,"Calendar");
});

test("the month poster lines up with the calendar and marks today and this week", () => {
  const c = vm.createContext({document:{body:{},addEventListener(){}}, window:{}});
  vm.runInContext(fs.readFileSync("faces.js","utf8"), c);
  const month = iso => {
    const html = c.monthTable(new Date(iso + "T12:00:00Z"));
    return {html, rows: html.split("<tr").slice(2).map(row => [...row.matchAll(/<td class="(\w*)">(\d*)/g)].map(m => [m[2], m[1]]))};
  };
  for (const iso of ["2026-12-28","2026-02-10","2028-02-29","2027-08-01","2026-03-31"]) {
    const {html, rows} = month(iso), days = rows.flat(), last = new Date(Date.UTC(+iso.slice(0,4), +iso.slice(5,7), 0)).getUTCDate();
    assert.deepEqual(days.map(d => d[0]).filter(Boolean), Array.from({length:last}, (_, i) => String(i + 1)), iso);
    days.forEach(([n], i) => {
      if (n) assert.equal((new Date(iso.slice(0,8) + n.padStart(2,"0") + "T00:00:00Z").getUTCDay() + 6) % 7, i % 7, iso + " " + n);
    });
    assert.deepEqual(days.filter(d => d[1] === "today").map(d => +d[0]), [+iso.slice(8)]);
    // The weekday letters and one week stay when there is no room for the month.
    assert.equal(html.match(/<tr class="week">/g).length, 2);
    assert.ok(html.split('<tr class="week">')[2].split("</tr>")[0].includes('class="today"'));
  }
});
