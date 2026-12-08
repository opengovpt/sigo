'use strict';
// sigod's page: a person signs in to SIGO, reads each prepared import and confirms it. It talks only to sigod,
// on this computer. The token that confirms comes with the sign-in and lives in this page's memory only: it is
// in no address and in nothing the browser keeps, so opening the page again asks for the account again. Every
// text the page shows goes in as text, never as markup.

const $ = (id) => document.getElementById(id);
const el = (tag, text, cls) => {
  const e = document.createElement(tag);
  if (text != null) e.textContent = text;
  if (cls) e.className = cls;
  return e;
};

const KINDS = {modules: 'Módulos', courses: 'Cursos', actions: 'Ações de formação', trainees: 'Formandos'};
const FILES = {modules: 'modulos.xlsx', courses: 'cursos.xlsx', actions: 'acoes.xlsx', trainees: 'formandos.xlsx'};
// The columns of an import's rows, by the names the API gives them. A name not here shows as it is.
const COLUMNS = {
  code: 'Código', area: 'Área', name: 'Nome', active: 'Ativo', assessment: 'Avaliação', minutes: 'Minutos',
  description: 'Descrição', scale: 'Escala', finalGrade: 'Exige nota final', fullValidation: 'Exige validação completa',
  objectives: 'Objetivos', modules: 'Módulos', start: 'Início', end: 'Fim', course: 'Curso', regime: 'Regime',
  plan: 'Plano', funding: 'Financiamento', venue: 'Local', postalCode: 'Código postal', street: 'Morada',
  locality: 'Localidade', birthDate: 'Data de nascimento', sex: 'Sexo', document: 'Documento',
  documentNumber: 'N.º do documento', documentSubtype: 'Subtipo', documentValidUntil: 'Validade',
  issuedBy: 'Emitido por', issuedOn: 'Emitido em', nif: 'NIF', niss: 'NISS', nationality: 'Nacionalidade',
  otherNationality: 'Outra nacionalidade', origin: 'País de origem', otherOrigin: 'Outro país de origem',
  birthplace: 'Naturalidade', phone: 'Telefone', email: 'Email', guardianSIGO: 'N.º SIGO do encarregado',
  guardianSchooling: 'Escolaridade do encarregado',
};
const SWITCH = {true: 'sim', false: 'não'};
const SHOWN = 200; // the most rows the page shows; the file has them all
const SENDING = 'A enviar para o SIGO… Pode demorar alguns minutos. Não termine o sigod.';

let token = null; // the approver's, from the sign-in
let user = ''; // the SIGO user sigod is signed in with
let sigod = null; // what sigod tells anyone on this computer: its version, SIGO's address, whether it is signed in
let busy = false;
let ended = false;
const cards = new Map(); // a card for each prepared import, by its id

function show(id) {
  for (const s of ['ended', 'signin', 'work']) $(s).hidden = s !== id;
  $('quit').hidden = id !== 'work';
  $('account').hidden = id !== 'work';
}

// drop forgets the token and what came with it.
function drop() {
  token = null;
  user = '';
  for (const c of cards.values()) c.el.remove();
  cards.clear();
}

async function api(method, path) {
  const r = await fetch(path, {method, headers: {Authorization: 'Bearer ' + token}, cache: 'no-store'});
  if (r.status === 401) { // sigod signed out of SIGO, or started again: the token opens nothing now
    drop();
    throw new Error('closed');
  }
  return r;
}

const lines = (n) => (n === 1 ? '1 linha' : n + ' linhas');

function button(text, cls, run) {
  const b = el('button', text, cls);
  b.type = 'button';
  b.addEventListener('click', run);
  return b;
}

function save(blob, name) {
  const a = el('a');
  a.href = URL.createObjectURL(blob);
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 10000);
}

// quoted writes a program's path as a command line takes it.
function quoted(path) {
  if (/^[\w/.:\\-]+$/.test(path)) return path;
  if (path.includes('\\')) return '"' + path + '"'; // Windows, where no path has a quote
  return "'" + path.replace(/'/g, "'\\''") + "'";
}

async function refresh() {
  if (busy || ended) return;
  busy = true;
  try {
    if (token) {
      const r = await api('GET', '/v1/app').catch((e) => { if (e.message !== 'closed') throw e; });
      if (r && !r.ok) throw new Error(String(r.status));
      if (r) {
        const a = await r.json();
        user = a.user;
        $('who').textContent = (sigod.real ? 'No SIGO como ' : 'Num SIGO de teste (' + sigod.sigo + ') como ') + user;
        $('desktop').textContent = JSON.stringify({mcpServers: {sigo: {command: a.program, args: ['mcp']}}}, null, 2);
        $('code').textContent = 'claude mcp add sigo -- ' + quoted(a.program) + ' mcp';
        render(a.imports);
        show('work');
      }
    }
    if (!token) {
      const r = await fetch('/app/state', {cache: 'no-store'});
      if (!r.ok) throw new Error(String(r.status));
      sigod = await r.json();
      $('version').textContent = 'sigod ' + sigod.sigod;
      $('test').hidden = sigod.real;
      $('test').textContent = 'Este sigod não fala com o SIGO verdadeiro, mas com um SIGO de teste em ' + sigod.sigo + '.';
      $('again').hidden = !sigod.signedIn;
      show('signin');
    }
    $('offline').hidden = true;
  } catch (e) {
    $('offline').hidden = false;
  } finally {
    busy = false;
  }
}

// render shows the prepared imports, the newest first: those that wait, then those that went.
function render(list) {
  const seen = new Set();
  const order = {pending: [], done: []};
  for (const p of list) {
    seen.add(p.id);
    let c = cards.get(p.id);
    if (!c) {
      c = card();
      cards.set(p.id, c);
    }
    update(c, p);
    order[p.status === 'pending' || p.status === 'sending' ? 'pending' : 'done'].push(c.el);
  }
  for (const [id, c] of cards) {
    if (!seen.has(id)) {
      c.el.remove();
      cards.delete(id);
    }
  }
  for (const where of ['pending', 'done']) {
    const box = $(where);
    const same = box.children.length === order[where].length && order[where].every((e, i) => box.children[i] === e);
    if (!same) box.replaceChildren(...order[where]);
  }
  $('none').hidden = order.pending.length > 0;
  $('donetitle').hidden = order.done.length === 0;
}

function card() {
  const e = el('article', null, 'card');
  const c = {el: e, title: el('h3'), meta: el('p', null, 'meta'), body: el('div'), actions: el('div', null, 'actions'), status: null};
  e.append(c.title, c.meta, c.body, c.actions);
  return c;
}

function update(c, p) {
  if (c.status === p.status || c.confirming) return;
  c.status = p.status;
  c.title.textContent = (KINDS[p.kind] || p.kind) + ' · ' + lines(p.rows);
  c.meta.textContent = 'Para o ecrã «' + p.screen + '» do SIGO';
  if (p.status === 'pending') {
    table(c, p);
  } else if (p.status === 'sending') {
    c.actions.replaceChildren(el('p', SENDING, 'warn'));
  } else {
    answer(c, p);
  }
}

// table shows the import's rows, for the person to read before confirming. Confirmar comes only with them.
async function table(c, p) {
  c.body.replaceChildren(el('p', 'A ler as linhas…', 'small'));
  c.actions.replaceChildren();
  let t = null;
  try {
    const r = await api('GET', '/v1/imports/' + p.id + '/rows');
    if (r.ok) t = await r.json();
  } catch (e) { /* said below */ }
  if (c.status !== 'pending' || !token) return;
  if (!t) {
    c.body.replaceChildren(el('p', 'Não foi possível mostrar as linhas desta importação. Sem as ler, não se confirma.', 'notice bad'));
    c.actions.replaceChildren(button('Tentar de novo', 'quiet', () => table(c, p)));
    return;
  }
  const box = el('div', null, 'rows');
  const tb = el('table');
  const head = el('tr');
  for (const name of t.columns) head.append(el('th', COLUMNS[name] || name));
  tb.append(head);
  for (const row of t.rows.slice(0, SHOWN)) {
    const tr = el('tr');
    for (const cell of row) tr.append(el('td', SWITCH[cell] || cell));
    tb.append(tr);
  }
  box.append(tb);
  c.body.replaceChildren(box);
  if (t.rows.length > SHOWN) {
    c.body.append(el('p', 'Mostram-se as primeiras ' + SHOWN + ' de ' + t.rows.length + ' linhas. O ficheiro Excel tem todas.', 'small'));
  }
  waiting(c, p);
}

function waiting(c, p) {
  c.actions.replaceChildren(
    button('Descarregar o ficheiro Excel', 'quiet', async () => {
      try {
        const r = await api('GET', p.file);
        if (r.ok) save(await r.blob(), FILES[p.kind] || 'importacao.xlsx');
      } catch (e) { /* the page says what happened */ }
    }),
    button('Confirmar…', '', () => ask(c, p)),
  );
}

// ask is the second step: it says what will happen, and where, before the person sends.
function ask(c, p) {
  c.confirming = true;
  const text = 'Vai enviar ' + lines(p.rows) + ' para o ecrã «' + p.screen + '» do SIGO, na conta ' + user +
    '. Fica registado no SIGO, e o sigod não o desfaz.';
  c.actions.replaceChildren(
    el('p', text, 'warn'),
    button('Enviar para o SIGO', 'danger', () => send(c, p)),
    button('Cancelar', 'quiet', () => { c.confirming = false; waiting(c, p); }),
  );
}

async function send(c, p) {
  c.actions.replaceChildren(el('p', SENDING, 'warn'));
  let said;
  try {
    const r = await api('POST', p.confirm);
    if (r.ok) {
      c.confirming = false;
      update(c, await r.json());
      refresh();
      return;
    }
    const why = {404: 'o sigod já não a tem', 409: 'já foi enviada, ou está a ser'};
    said = 'Não foi enviada: ' + (why[r.status] || 'erro ' + r.status) + '.';
  } catch (e) {
    if (e.message === 'closed') return void refresh(); // the token had ended, so nothing was sent
    said = 'O sigod não respondeu, e não se sabe se a enviou. O estado aparece aqui quando ele voltar a responder.';
  }
  c.confirming = false;
  c.status = null; // the next reading says what became of it
  c.body.replaceChildren();
  c.actions.replaceChildren(el('p', said, 'warn'));
  refresh();
}

// answer shows what became of an import that went, or failed.
function answer(c, p) {
  c.body.replaceChildren();
  c.actions.replaceChildren();
  if (p.status === 'failed') {
    c.body.append(el('p', 'Falhou. O sigod disse: «' + (p.error || 'sem explicação') + '»', 'notice bad'),
      el('p', 'Pode ter chegado ao SIGO. Veja no SIGO antes de a preparar de novo.'));
    return;
  }
  const a = p.sigo || {};
  c.body.append(el('p', a.message ? 'Enviada. O SIGO respondeu: «' + a.message + '»' : 'Enviada. O SIGO não mostrou nenhuma mensagem nova.', 'notice'));
  if (a.question) c.body.append(el('p', 'O SIGO fez uma pergunta, a que o sigod não responde. Veja no SIGO.', 'notice bad'));
  if (a.fileName) {
    c.actions.append(button('Descarregar o ficheiro que o SIGO devolveu', 'quiet', async () => {
      try {
        const r = await api('GET', '/v1/imports/' + p.id);
        const whole = r.ok ? await r.json() : {};
        if (!whole.sigo || !whole.sigo.file) return;
        const bytes = Uint8Array.from(atob(whole.sigo.file), (ch) => ch.charCodeAt(0));
        save(new Blob([bytes]), a.fileName);
      } catch (e) { /* the page says what happened */ }
    }));
  }
}

$('form').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  const err = $('signinerror');
  err.hidden = true;
  $('enter').disabled = true;
  try {
    const r = await fetch('/app/sign-in', {
      method: 'POST', headers: {'Content-Type': 'application/json'}, cache: 'no-store',
      body: JSON.stringify({user: $('user').value, password: $('password').value}),
    });
    const j = await r.json().catch(() => ({}));
    if (r.ok && j.token) {
      token = j.token;
      $('password').value = '';
      await refresh();
    } else {
      if (j.sigo) err.textContent = 'O SIGO não aceitou a entrada. Disse: «' + j.sigo + '» Confirme os dados antes de tentar de novo.';
      else if (r.status === 409) err.textContent = 'O sigod está ligado ao SIGO com outra conta. Entre com essa conta, ou termine o sigod e abra-o de novo.';
      else if (r.status === 423) err.textContent = 'Está uma importação a caminho do SIGO. Entre quando ela terminar.';
      else err.textContent = 'Não foi possível entrar no SIGO (erro ' + r.status + '). Tente de novo daqui a pouco.';
      err.hidden = false;
    }
  } catch (e) {
    err.textContent = 'O sigod não respondeu.';
    err.hidden = false;
  } finally {
    $('enter').disabled = false;
  }
});

$('signout').addEventListener('click', async () => {
  const waits = [...cards.values()].some((c) => c.status === 'pending');
  if (waits && !confirm('Sair do SIGO? As importações à espera de confirmação perdem-se.')) return;
  try {
    const r = await api('POST', '/v1/app/sign-out');
    if (r.ok) drop();
    else alert(r.status === 409 ? 'Há uma importação a caminho do SIGO. Espere que termine.' : 'Não foi possível sair do SIGO (erro ' + r.status + ').');
  } catch (e) { /* the page says what happened */ }
  refresh();
});

$('quit').addEventListener('click', async () => {
  if (!confirm('Terminar o sigod? Sai do SIGO e deixa de responder à sua IA. As importações à espera perdem-se.')) return;
  try {
    const r = await api('POST', '/v1/app/quit');
    if (r.ok) {
      ended = true;
      drop();
      show('ended');
    }
  } catch (e) { /* the page says what happened */ }
});

for (const b of document.querySelectorAll('[data-copy]')) {
  b.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText($(b.dataset.copy).textContent);
      b.textContent = 'Copiado';
      setTimeout(() => { b.textContent = 'Copiar'; }, 2000);
    } catch (e) { /* the text is there to select */ }
  });
}

refresh();
setInterval(() => { if (document.visibilityState === 'visible') refresh(); }, 3000);
