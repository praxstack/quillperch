// What the desk asks when its saved day and the clock differ.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs"), vm = require("node:vm");
function guard(state, now = "2026-12-24T09:00:00Z") {
  const asked = [], noop = () => {};
  const element = tag => ({tag, children: [], setAttribute: noop, appendChild(n) { this.children.push(n); n.parentNode = this; },
    removeChild: noop, addEventListener: noop, focus: noop, querySelector() { return this; }});
  const c = vm.createContext({illustratedTap: {opened() {}}, 
    document: {getElementById: () => c.frame, addEventListener: noop, createElement: element, body: {appendChild(n) { n.parentNode = this; asked.push(n); }, removeChild: noop}},
    frame: element("div"), performance: {now: () => 0}, utcShift: 0, clockDelta: 0, screenText: x => x, timeText: x => x,
    Date: class extends Date { constructor(...a) { super(...(a.length ? a : [Date.parse(now)])); } static now() { return Date.parse(now); } },
    interruptWelcome: noop, save: noop, update: noop, tick: noop, init() { c.turned = true; },
    state: {duration: 25, left: 1500, end: 0, ...state}});
  c.window = c; c.Date.prototype.getTimezoneOffset = () => 0;
  vm.runInContext(fs.readFileSync("kindle/offline/web/guard.js", "utf8"), c);
  const bridge = {};
  c.deskGuard(bridge, noop);
  const words = () => asked.map(n => n.children.map(x => x.textContent).join("|")).join();
  const tap = name => asked.at(-1).children.find(x => x.textContent === name).onclick();
  return {c, bridge, words, tap, open: bridge.check()};
}
test("a saved day one ahead of the clock waits for the clock", () => {
  const g = guard({day: "2026-12-25"});
  assert.equal(g.open, true); assert.equal(g.words(), "");
});
test("a clock set back a day is not a flight", () => {
  const g = guard({day: "2026-12-25", lastTrustedMs: Date.parse("2026-12-25T09:00:00Z")});
  assert.equal(g.open, false); assert.match(g.words(), /earlier than the saved desk/); assert.doesNotMatch(g.words(), /Use displayed date/);
});
test("a saved day far ahead still asks", () => {
  const g = guard({day: "2026-12-27"});
  assert.equal(g.open, false); assert.match(g.words(), /Check clock/); assert.equal(g.c.state.clockHold, true);
});
test("a few days away is a welcome and keeps the finished session", () => {
  const end = Date.parse("2026-12-20T10:25:00Z");
  const g = guard({day: "2026-12-20", end, lastTrustedMs: end - 600000});
  assert.equal(g.open, false);
  assert.match(g.words(), /Welcome back/); assert.doesNotMatch(g.words(), /Check clock|credit/);
  assert.equal(g.c.state.end, end); assert.ok(!g.c.state.clockHold);
  g.tap("Yes, start today");
  assert.equal(g.bridge.blocked(), false); assert.equal(g.c.turned, true); assert.equal(g.c.state.end, end);
});
test("a held clock still asks after a few days", () => {
  const g = guard({day: "2026-12-20", clockHold: true});
  assert.match(g.words(), /Check clock/);
});
// Old browsers read a bare date as local midnight or not at all. The Kindle's
// showed no coming events, and a day ahead was not noticed.
for (const [name, read] of [["local midnight", at => at - 19800000], ["nothing", () => NaN]])
  test("tomorrow is tomorrow where a bare date means " + name, () => {
    const desk = fs.readFileSync("desk.js", "utf8"), bare = /^\d{4}-\d\d-\d\d$/;
    const cut = (from, to) => desk.slice(desk.indexOf(from), desk.indexOf(to, desk.indexOf(from)));
    class Old extends Date {
      constructor(...a) { super(...(!a.length ? [Old.now()] : bare.test(a[0]) ? [Old.parse(a[0])] : a)); }
      static now() { return Date.parse("2026-12-27T00:30:00Z"); }
      static parse(text) { return bare.test(text) ? read(Date.parse(text)) : Date.parse(text); }
      toISOString() { return isNaN(this) ? "Invalid Date" : super.toISOString(); }
    }
    const c = vm.createContext({Date: Old, utcShift: 19800000, clockDelta: 0, state: {day: "2026-12-27"}});
    c.window = c;
    vm.runInContext(cut("function now() {", "var state = {}") + cut("function dayWord(", "// What cannot be undone"), c);
    assert.deepEqual([c.offset(-1), c.offset(0), c.offset(1), c.offset(13)], ["2026-12-26", "2026-12-27", "2026-12-28", "2027-01-09"]);
    assert.equal(c.dayWord("2026-12-28"), "Tomorrow");
    c.state.day = "2026-12-28";
    assert.equal(c.day(), "2026-12-28");
  });
test("no page script reads a bare date", () => {
  const files = ["", "kindle/offline/web/", "mac/"].flatMap(dir => fs.readdirSync(dir || ".").filter(n => n.endsWith(".js") && !n.startsWith("test_")).map(n => dir + n));
  const bare = [];
  for (const file of files)
    fs.readFileSync(file, "utf8").split("\n").forEach((line, n) => {
      const reads = (line.match(/Date\.parse\(|new Date\((day\(|offset\(|date\)|key\)|["'])/g) || []).length, zoned = (line.match(/"(T00:00:00|:00)?Z"/g) || []).length;
      if (reads > zoned) bare.push(file + ":" + (n + 1));
    });
  assert.deepEqual(bare, []);
});
