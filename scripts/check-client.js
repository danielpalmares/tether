// Valida os <script> inline das páginas do cliente para o navegador da TV.
//
// A Samsung Tizen 6.5 roda Chromium ~76: `?.` e `??` são SyntaxError e derrubam
// o <script> INTEIRO em silêncio — a TV fica com a tela morta, sem log. Este
// check roda `node --check` em cada bloco e procura essas sintaxes.
//
// Uso: node scripts/check-client.js
const fs = require('fs');
const os = require('os');
const path = require('path');
const { execFileSync } = require('child_process');

const webDir = path.join(__dirname, '..', 'cmd', 'host', 'web');
const pages = fs.readdirSync(webDir).filter((f) => f.endsWith('.html'));
const files = pages.map((p) => path.join(webDir, p)).concat(path.join(webDir, 'sw.js'));

// Sintaxes posteriores ao Chromium 76 que já quebraram (ou quebrariam) a TV.
const forbidden = [
  { re: /\?\.(?![0-9])/, name: 'optional chaining (?.)' },
  { re: /\?\?/, name: 'nullish coalescing (??)' },
  { re: /\?\?=|\|\|=|&&=/, name: 'logical assignment' },
];

let failures = 0;
for (const file of files) {
  const src = fs.readFileSync(file, 'utf8');
  const blocks = file.endsWith('.js')
    ? [src]
    : [...src.matchAll(/<script(?![^>]*\bsrc=)[^>]*>([\s\S]*?)<\/script>/g)].map((m) => m[1]);

  blocks.forEach((code, i) => {
    const label = `${path.basename(file)}#${i + 1}`;
    // Remove strings e comentários antes de procurar sintaxe proibida.
    const stripped = code
      .replace(/\/\*[\s\S]*?\*\//g, '')
      .replace(/(^|[^:\\])\/\/.*$/gm, '$1')
      .replace(/'(?:[^'\\\n]|\\.)*'|"(?:[^"\\\n]|\\.)*"|`(?:[^`\\]|\\.)*`/g, '""');
    for (const f of forbidden) {
      if (f.re.test(stripped)) {
        console.error(`FAIL ${label}: ${f.name} não roda no Chromium 76 da TV`);
        failures++;
      }
    }

    const tmp = path.join(os.tmpdir(), `tether-check-${process.pid}-${i}.js`);
    fs.writeFileSync(tmp, code);
    try {
      execFileSync(process.execPath, ['--check', tmp], { stdio: 'pipe' });
    } catch (e) {
      console.error(`FAIL ${label}: erro de sintaxe\n${e.stderr.toString()}`);
      failures++;
    } finally {
      fs.unlinkSync(tmp);
    }
  });
  if (blocks.length) console.log(`ok   ${path.basename(file)} (${blocks.length} bloco(s))`);
}

process.exit(failures ? 1 : 0);
