// The page and the Go store turn a day the same way. TestNewDay in
// kindle/offline/newday_test.go holds the same cases and the same results.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs"), vm = require("node:vm");
const c = vm.createContext({addEventListener() {}});
c.window = c;
const now = fs.readFileSync("now.js", "utf8");
vm.runInContext(now.slice(now.indexOf("function turnDay("), now.indexOf("function unfinished(")), c);
vm.runInContext(fs.readFileSync("kindle/offline/web/commands.js", "utf8"), c);
const plain = x => JSON.parse(JSON.stringify(x));
const parked = {id: "73b2ccdb4f8efbc845b9f0496238c1f6", text: "Call the bank", at: 1735603200000, done: false};
const cases = [
  ["ticked work is over", {tasks: ["A", "B", "", "D"], done: [true, false, false, true]}, ["", "B", "", ""], []],
  ["all four ticked", {tasks: ["A", "B", "C", "D"], done: [true, true, true, true]}, ["", "", "", ""], []],
  ["the plan leads", {tasks: ["A", "B", "", ""], done: [true], tomorrow: {date: "2025-01-01", tasks: ["P", "", "Q", ""]}}, ["P", "B", "Q", ""], []],
  ["planned again", {tasks: ["P", "B", "", ""], done: [], tomorrow: {date: "2025-01-01", tasks: ["P", "", "", ""]}}, ["P", "B", "", ""], []],
  ["no room left", {tasks: ["Call the bank", "", "", ""], done: [], tomorrow: {date: "2025-01-01", tasks: ["P", "Q", "R", "S"]}}, ["P", "Q", "R", "S"], [parked]],
  ["a later plan waits", {tasks: ["A", "B", "", ""], done: [true], tomorrow: {date: "2025-01-02", tasks: ["P", "", "", ""]}}, ["", "B", "", ""], []],
];
for (const [name, given, tasks, captures] of cases) test("a new day: " + name, () => {
  const old = {day: "2024-12-31", count: 3, ...given}, before = plain(old);
  const next = c.turnedDay(old, "2025-01-01");
  assert.deepEqual(plain(old), before);
  assert.deepEqual(plain(next.tasks), tasks);
  assert.deepEqual(plain(next.captures || []), captures);
  assert.deepEqual([next.day, plain(next.done), next.count], ["2025-01-01", [], 0]);
  assert.equal(!!next.tomorrow, name === "a later plan waits");
});
test("a new day is sent as one step, with nothing repeated", () => {
  const old = {day: "2024-12-31", tasks: ["Call the bank", "", "", ""], done: [], count: 1, history: {}, extra: [], events: [],
    tomorrow: {date: "2025-01-01", tasks: ["P", "Q", "R", "S"]}};
  assert.deepEqual(plain(c.deskEdits(old, c.turnDay(plain(old), "2025-01-01"))), [{kind: "NextDay", value: "2025-01-01"}]);
});

const full = {id: "0".repeat(31) + "1", text: "Thought", at: 1, done: false};
test("a full parked list keeps the task in the day's note", () => {
  const rows = Array.from({length: 100}, (_, i) => ({...full, id: (i + 1).toString(16).padStart(32, "0")}));
  const next = c.turnedDay({day: "2024-01-01", tasks: ["A", "B", "", ""], done: [], count: 0, journal: {"2024-01-01": "Good day"}, captures: rows,
    tomorrow: {date: "2024-01-02", tasks: ["P", "Q", "R", "S"]}}, "2024-01-02");
  assert.deepEqual(plain(next.journal), {"2024-01-01": "Good day\nUnfinished: A\nUnfinished: B"});
  assert.equal(next.captures.length, 100);
});
test("a full note passes the task on to the new day", () => {
  const rows = Array.from({length: 100}, (_, i) => ({...full, id: (i + 1).toString(16).padStart(32, "0")}));
  const next = c.turnedDay({day: "2024-01-01", tasks: ["A", "B", "", ""], done: [], count: 0, journal: {"2024-01-01": "a".repeat(1495)}, captures: rows,
    tomorrow: {date: "2024-01-02", tasks: ["P", "Q", "R", "S"]}}, "2024-01-02");
  assert.equal(next.journal["2024-01-02"], "Unfinished: A\nUnfinished: B");
});
test("a step moves with its task, also to the parked list", () => {
  const step = (task, text) => ({task, text});
  const next = c.turnedDay({day: "2024-01-01", tasks: ["A", "B", "C", ""], done: [], count: 0, step1: step("B", "Open the book"), step2: step("C", "Call Sam"),
    tomorrow: {date: "2024-01-02", tasks: ["P", "Q", "", "R"]}}, "2024-01-02");
  assert.deepEqual(plain(next.tasks), ["P", "Q", "A", "R"]);
  assert.deepEqual(plain(next.captures.map(row => row.text)), ["B \u00b7 Next: Open the book", "C \u00b7 Next: Call Sam"]);
  const moved = c.turnedDay({day: "2024-01-01", tasks: ["A", "B", "", ""], done: [true], count: 0, step1: step("B", "Open the book"),
    tomorrow: {date: "2024-01-02", tasks: ["P", "Q", "", ""]}}, "2024-01-02");
  assert.deepEqual([plain(moved.tasks), plain(moved.step2)], [["P", "Q", "B", ""], step("B", "Open the book")]);
});
test("an untouched blank takes what the other device planned", () => {
  const base = {day: "2024-01-01", tasks: ["A", "B", "", ""], done: [true], count: 1, history: {}, extra: [], events: [], journal: {}};
  const op = {kind: "PlanTomorrow", value: {date: "2024-01-02", tasks: ["", "B", "Y", ""]}};
  const other = {...base, tomorrow: {date: "2024-01-02", tasks: ["X", "B", "", ""]}};
  assert.deepEqual(plain(c.rebaseEdits([op], base, other))[0].value.tasks, ["X", "B", "Y", ""]);
  assert.deepEqual(plain(c.rebaseEdits([op], base, {...base, count: 2}))[0].value.tasks, ["", "B", "Y", ""]);
});
test("an untouched blank stays blank when nobody planned", () => {
  const op = {value: {date: "2024-01-02", tasks: ["", "B", "Y", ""]}};
  c.joinPlan(op, ["", "B", "", ""], {day: "2024-01-01", tasks: ["A", "B", "", ""], done: [true]}, ["", "B", "", ""]);
  assert.deepEqual(plain(op.value.tasks), ["", "B", "Y", ""]);
});
test("a moved step and a kept task are part of the new day, not edits of their own", () => {
  const rows = Array.from({length: 100}, (_, i) => ({...full, id: (i + 1).toString(16).padStart(32, "0")}));
  const old = {day: "2024-01-01", tasks: ["A", "B", "C", ""], done: [], count: 0, history: {}, extra: [], events: [], journal: {}, captures: rows,
    step0: {task: "A", text: "Start"}, tomorrow: {date: "2024-01-02", tasks: ["P", "Q", "", "R"]}};
  assert.deepEqual(plain(c.deskEdits(old, c.turnDay(plain(old), "2024-01-02"))), [{kind: "NextDay", value: "2024-01-02"}]);
});
