// node build.mjs [desk source folder] writes the website to dist/. The desk on
// the page is the real one, with made-up tasks and no network.
import { cpSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(process.argv[2] || join(here, ".."));
const out = join(here, "dist"), desk = join(out, "try");
rmSync(out, { recursive: true, force: true });
mkdirSync(desk, { recursive: true });
for (const name of readdirSync(join(here, "src"))) cpSync(join(here, "src", name), join(out, name), { recursive: true });
cpSync(join(here, "fonts"), join(out, "fonts"), { recursive: true });
for (const name of ["icon.png", "icon-small.svg"]) cpSync(join(root, "art", name), join(out, name));

const page = readFileSync(join(root, "index.html"), "utf8");
const files = [...page.matchAll(/(?:src|href)="\/([\w-]+\.(?:js|css))"/g)].map((m) => m[1]);
for (const name of files) cpSync(join(root, name), join(desk, name));
cpSync(join(here, "demo.js"), join(desk, "demo.js"));
cpSync(join(here, "demo.css"), join(desk, "demo.css"));
writeFileSync(join(desk, "index.html"), page
  .replace(/(src|href)="\/([\w-]+\.(?:js|css))"/g, '$1="$2"')
  .replace("<title>Quillperch</title>", '<title>Try the Quillperch desk</title>\n    <meta name="robots" content="noindex">')
  .replace("</head>", '  <link rel="stylesheet" href="demo.css" />\n  </head>')
  .replace('data-epoch="<!--desk-epoch-->" data-offset="<!--desk-clock-->"', "")
  .replace('<script src="quotes.js">', '<script src="demo.js"></script>\n    <script src="quotes.js">'));
// The Mac app's own scenery, drawn small for the last screen.
const mac = readFileSync(join(root, "mac", "desktop.js"), "utf8");
const cut = (from, to) => mac.slice(mac.indexOf(from), mac.indexOf(to, mac.indexOf(from)));
writeFileSync(join(out, "scenery.js"), "(function () {\n" + cut("  var skies = {", "  // Theme cards show") + cut("  function landscape(", "\n  }\n") + "\n  }\n  window.landscape = landscape;\n})();\n");
console.log("built", out);
