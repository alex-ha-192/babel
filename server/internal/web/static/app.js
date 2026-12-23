"use strict";
// Text from books and from outside is only ever written with textContent.

const $ = (id) => document.getElementById(id);

function el(tag, props, ...children) {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children);
  return node;
}

class ApiError extends Error {
  constructor(status, code, message) {
    super(message || "Something went wrong.");
    this.status = status;
    this.code = code;
  }
}

async function send(method, path, body, type) {
  const init = { method, credentials: "same-origin", headers: {} };
  if (body !== undefined) {
    init.body = type ? body : JSON.stringify(body);
    init.headers["Content-Type"] = type || "application/json";
  }
  let res;
  try {
    res = await fetch("/api/v1" + path, init);
  } catch {
    throw new ApiError(0, "network", "The server can't be reached.");
  }
  const data = res.status === 204 ? null : await res.json().catch(() => null);
  if (!res.ok) throw new ApiError(res.status, data?.error?.code, data?.error?.message);
  return data;
}

// api signs out on 401 and asks for the password again when the server does.
async function api(method, path, body, type) {
  try {
    return await send(method, path, body, type);
  } catch (e) {
    if (e.code === "reauth_required" && await askPassword()) return send(method, path, body, type);
    if (e.status === 401 && !$("app").hidden) showGate(false);
    throw e;
  }
}

function askPassword() {
  const dialog = $("confirm"), form = $("confirm-form"), error = dialog.querySelector(".error");
  form.reset();
  error.textContent = "";
  dialog.showModal();
  return new Promise((resolve) => {
    let ok = false;
    form.onsubmit = async (event) => {
      event.preventDefault();
      try {
        await send("POST", "/session/reauth", { password: form.password.value });
        ok = true;
        dialog.close();
      } catch (e) {
        error.textContent = e.message;
      }
    };
    dialog.onclose = () => { form.reset(); resolve(ok); };
  });
}

// run shows a failure in the dialog or status line it came from.
async function run(where, action) {
  const error = where.querySelector(".error");
  if (error) error.textContent = "";
  try {
    await action();
  } catch (e) {
    if (error) {
      error.textContent = e.message;
      error.scrollIntoView({ block: "nearest" });
    }
  }
}

// twice makes a button ask before it does something that can't be taken back.
function twice(button, action) {
  const label = button.textContent;
  let armed = false;
  button.onclick = () => {
    if (!armed) {
      armed = true;
      button.textContent = "Press again to remove";
      setTimeout(() => { armed = false; button.textContent = label; }, 4000);
      return;
    }
    armed = false;
    button.textContent = label;
    action();
  };
}

// Sign-in and first run.

let setup = false;

function showGate(firstRun) {
  setup = firstRun;
  stopPolling();
  for (const d of document.querySelectorAll("dialog[open]")) d.close();
  $("app").hidden = true;
  $("gate").hidden = false;
  $("gate-title").textContent = firstRun ? "Set up Babel" : "Sign in";
  $("gate-submit").textContent = firstRun ? "Create account" : "Sign in";
  $("setup-help").hidden = $("code-row").hidden = !firstRun;
  const form = $("gate-form");
  form.reset();
  form.password.autocomplete = firstRun ? "new-password" : "current-password";
  form.password.minLength = firstRun ? 12 : 1;
  form.setup_code.required = firstRun;
}

$("gate-form").onsubmit = async (event) => {
  event.preventDefault();
  const form = event.target;
  const body = { username: form.username.value, password: form.password.value };
  if (setup) body.setup_code = form.setup_code.value.trim();
  $("gate-error").textContent = "";
  $("gate-submit").disabled = true;
  try {
    await send("POST", setup ? "/setup" : "/session", body);
    form.reset();
    await showApp();
  } catch (e) {
    if (e.code === "already_set_up") showGate(false);
    $("gate-error").textContent = e.message;
  } finally {
    $("gate-submit").disabled = false;
  }
};

// The library.

let books = [];
let next = null;
let timer = 0;

function stopPolling() {
  clearTimeout(timer);
  timer = 0;
}

async function showApp() {
  $("gate").hidden = true;
  $("app").hidden = false;
  await load(50);
}

let query = "", loads = 0;

// load fetches at least want books from the newest, or all that match the
// search.
async function load(want) {
  stopPolling();
  // A slower, older answer must not replace a newer one.
  const mine = ++loads;
  const found = [];
  let after = "", page;
  do {
    let more = after ? "&after=" + encodeURIComponent(after) : "";
    if (query) more += "&q=" + encodeURIComponent(query);
    page = await api("GET", "/books?limit=" + Math.min(100, Math.max(1, want - found.length)) + more);
    if (mine !== loads) return;
    found.push(...page.books);
    after = page.next;
  } while (after && found.length < want);
  books = found;
  next = after;
  $("library-error").textContent = "";
  draw(page.rejected_files, page.total);
  if (books.some((b) => b.state === "finding_details")) {
    timer = setTimeout(() => load(books.length).catch(failed), 2000);
  }
}

const rows = new Map();

function row(book) {
  const key = JSON.stringify([book.state, book.title, book.authors, book.year, book.cover_version]);
  const old = rows.get(book.id);
  if (old?.key === key) return old.node;
  const waiting = book.state === "finding_details";
  const cover = book.cover_version
    ? el("img", { className: "cover", alt: "", loading: "lazy", src: `/api/v1/books/${encodeURIComponent(book.id)}/cover/small?v=${Number(book.cover_version)}` })
    : el("div", { className: "cover waiting", role: "img", ariaLabel: "Cover on its way" });
  const change = el("button", { type: "button", className: "link", textContent: "Change", ariaLabel: "Change details for " + book.title });
  change.onclick = () => openBook(book.id);
  const sub = [book.authors.join(", "), book.year].filter(Boolean).join(", ");
  const about = el("div", { className: "about" },
    el("div", { className: "title", textContent: book.title }),
    el("div", { className: "sub", textContent: sub }),
    el("div", { className: "sub", textContent: waiting ? "Finding a cover" : "" }));
  const node = el("li", {}, cover, about, change);
  rows.set(book.id, { key, node });
  return node;
}

const failed = (e) => { $("library-error").textContent = e.message; };

function draw(rejected, total) {
  $("books").replaceChildren(...books.map(row));
  $("empty").hidden = books.length > 0 || query !== "";
  $("no-match").hidden = books.length > 0 || query === "";
  $("search").hidden = total === 0 && query === "";
  const many = total === 1 ? "1 book" : `${total} books`;
  $("count").textContent = total === 0 ? "" : query ? `${many} found` : many;
  $("more").hidden = !next;
  $("rejected").hidden = !rejected.length;
  const why = {
    not_an_epub: "not an EPUB", unsafe_archive: "unsafe archive", book_too_large: "too large",
    book_too_complex: "too complex", copy_protected: "copy protected",
  };
  $("rejected-list").replaceChildren(...rejected.map((f) =>
    el("li", { textContent: f.name + ": " + (why[f.code] || f.code) })));
}

let loadingMore = false;
async function more() {
  if (loadingMore || !next) return;
  loadingMore = true;
  try {
    await load(books.length + 50);
  } catch (e) {
    failed(e);
  } finally {
    loadingMore = false;
  }
}
$("more").onclick = more;
// The next books arrive as the end of the list comes into view.
new IntersectionObserver(([seen]) => { if (seen.isIntersecting && !$("library-error").textContent) more(); },
  { root: document.querySelector(".library"), rootMargin: "400px" }).observe($("more"));

let typing = 0;
$("search").oninput = () => {
  clearTimeout(typing);
  typing = setTimeout(() => {
    query = $("search").value.trim();
    document.querySelector(".library").scrollTop = 0;
    load(50).catch(failed);
  }, 250);
};

// Why a book was refused, in words that say what to do about it.
const refusals = {
  copy_protected: "This book is copy protected (DRM), so Babel can't add it.",
  not_an_epub: "This isn't a working EPUB or KEPUB file.",
  unsafe_archive: "This file is built in an unsafe way, so Babel won't add it.",
  book_too_large: "This book is too large.",
  book_too_complex: "This book is too complex for Babel to check safely.",
  duplicate_book: "Already in your library.",
};

// Leaving the page would drop the files still waiting.
addEventListener("beforeunload", (event) => { if (busy) event.preventDefault(); });

// Uploads go one at a time.

const queue = [];
let busy = false, added = 0;

function isBook(name) {
  return /\.(epub|kepub)$/i.test(name);
}

function enqueue(files) {
  if ($("app").hidden) return;
  if (!busy) {
    $("upload-problems").replaceChildren();
    added = 0;
  }
  const good = files.filter((f) => isBook(f.name));
  if (good.length < files.length) {
    problem(`${files.length - good.length} file(s) skipped. Only EPUB and KEPUB books can be added.`);
  }
  if (good.length) {
    // New books go to the top of the whole library.
    query = $("search").value = "";
    document.querySelector(".library").scrollTop = 0;
  }
  queue.push(...good);
  if (!busy) work();
}

function problem(text) {
  $("upload-problems").append(el("li", { textContent: text }));
}

// XMLHttpRequest, because fetch can't report upload progress.
function put(file) {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open("POST", "/api/v1/books?name=" + encodeURIComponent(file.name.slice(0, 200)));
    x.setRequestHeader("Content-Type", "application/epub+zip");
    x.upload.onprogress = (e) => { if (e.lengthComputable) $("upload-progress").value = e.loaded / e.total; };
    x.onload = () => {
      if (x.status === 201) return resolve();
      let error;
      try { error = JSON.parse(x.responseText).error; } catch { error = null; }
      reject(new ApiError(x.status, error?.code, error?.message));
    };
    x.onerror = () => reject(new ApiError(0, "network", "The upload was cut off."));
    x.send(file);
  });
}

async function work() {
  busy = true;
  while (queue.length) {
    const file = queue.shift();
    $("upload-status").textContent = `Adding ${file.name}` + (queue.length ? `, ${queue.length} more to go` : "");
    $("upload-progress").value = 0;
    $("upload-progress").hidden = false;
    try {
      await put(file);
      added++;
      await load(Math.max(50, books.length + 1));
    } catch (e) {
      if (e.status === 401) {
        queue.length = 0;
        showGate(false);
        break;
      }
      problem(`${file.name}: ${refusals[e.code] || e.message}`);
    }
  }
  $("upload-progress").hidden = true;
  $("upload-status").textContent = added === 0 ? "No books were added." : added === 1 ? "1 book added." : `${added} books added.`;
  busy = false;
}

$("choose").onclick = () => $("files").click();
$("files").onchange = (event) => {
  enqueue([...event.target.files]);
  event.target.value = "";
};

// Folders are walked; hidden files are left out.
async function walk(entry, out) {
  if (entry.name.startsWith(".") || out.length > 5000) return;
  if (entry.isFile) {
    out.push(await new Promise((ok, no) => entry.file(ok, no)));
    return;
  }
  const reader = entry.createReader();
  for (;;) {
    const batch = await new Promise((ok, no) => reader.readEntries(ok, no));
    if (!batch.length) return;
    for (const child of batch) await walk(child, out);
  }
}

const hasFiles = (event) => event.dataTransfer.types.includes("Files");

addEventListener("dragover", (event) => {
  if (!hasFiles(event)) return;
  event.preventDefault();
  $("app").classList.add("dragging");
});
addEventListener("dragleave", (event) => {
  if (!event.relatedTarget) $("app").classList.remove("dragging");
});
addEventListener("drop", async (event) => {
  if (!hasFiles(event)) return;
  event.preventDefault();
  $("app").classList.remove("dragging");
  // Entries must be taken before the first await.
  const entries = [...event.dataTransfer.items].map((i) => i.webkitGetAsEntry?.()).filter(Boolean);
  const plain = [...event.dataTransfer.files];
  const found = [];
  try {
    for (const entry of entries) await walk(entry, found);
  } catch {
    problem("A folder could not be read.");
  }
  enqueue(entries.length ? found : plain);
});

for (const button of document.querySelectorAll("dialog .close")) {
  button.onclick = () => button.closest("dialog").close();
}

// Changing a book.

let current = null;

async function openBook(id) {
  const dialog = $("change");
  current = id;
  $("matches").replaceChildren();
  $("match-form").reset();
  $("cover-file").value = "";
  dialog.querySelector(".error").textContent = "";
  $("download").href = "/api/v1/books/" + encodeURIComponent(id) + "/file";
  // Nothing can be typed until the details are in, or their arrival would
  // overwrite it.
  editable(false);
  dialog.showModal();
  await run(dialog, async () => {
    const book = await api("GET", "/books/" + encodeURIComponent(id));
    if (current !== id) return;
    fill(book);
    editable(true);
  });
}

function editable(yes) {
  for (const field of $("edit-form").elements) field.disabled = !yes;
}

function fill(book) {
  const form = $("edit-form");
  form.title.value = book.title;
  form.authors.value = book.authors.join("\n");
  form.year.value = book.year ?? "";
  form.language.value = book.language ?? "";
  form.description.value = book.description ?? "";
}

const bookPath = () => "/books/" + encodeURIComponent(current);
const refresh = () => load(Math.max(50, books.length));

$("edit-form").onsubmit = (event) => {
  event.preventDefault();
  const form = event.target;
  run($("change"), async () => {
    await api("PATCH", bookPath(), {
      title: form.title.value,
      authors: form.authors.value.split("\n").map((a) => a.trim()).filter(Boolean),
      year: form.year.value === "" ? null : Number(form.year.value),
      language: form.language.value.trim() || null,
      description: form.description.value || null,
    });
    $("change").close();
    await refresh();
  });
};

$("match-form").onsubmit = (event) => {
  event.preventDefault();
  const q = event.target.q.value.trim();
  run($("change"), async () => {
    $("matches").replaceChildren(el("li", { textContent: "Searching…" }));
    const { matches } = await api("GET", bookPath() + "/matches" + (q ? "?q=" + encodeURIComponent(q) : ""));
    if (!matches.length) {
      $("matches").replaceChildren(el("li", { textContent: "Nothing found." }));
      return;
    }
    $("matches").replaceChildren(...matches.map((m) => {
      const use = el("button", { type: "button", textContent: "Use this" });
      use.onclick = () => run($("change"), async () => {
        use.disabled = true;
        fill(await api("POST", bookPath() + "/match", { match_id: m.match_id }));
        await refresh();
        $("change").close();
      });
      // Previews are only ever loaded from this server.
      const preview = m.cover_preview?.startsWith("/api/v1/match-covers/")
        ? el("img", { className: "cover", alt: "", src: m.cover_preview })
        : el("div", { className: "cover waiting" });
      const text = [m.authors.join(", "), m.year].filter(Boolean).join(", ");
      return el("li", {}, preview,
        el("div", { className: "about" }, el("div", { className: "title", textContent: m.title }), el("div", { className: "sub", textContent: text })),
        use);
    }));
  });
};

$("cover-file").onchange = (event) => {
  const file = event.target.files[0];
  if (!file) return;
  run($("change"), async () => {
    await api("PUT", bookPath() + "/cover", file, file.type || "image/jpeg");
    await refresh();
    $("change").close();
  });
};

twice($("remove-book"), () => run($("change"), async () => {
  await api("DELETE", bookPath());
  rows.delete(current);
  $("change").close();
  await refresh();
}));

// Devices, sharing, password and activity.

const when = (t) => new Date(t).toLocaleString();

async function fillDevices() {
  const [{ devices }, settings, { entries }] = await Promise.all([
    api("GET", "/devices"), api("GET", "/settings"), api("GET", "/audit"),
  ]);
  $("device-list").replaceChildren(...devices.map((d) => {
    const remove = el("button", { type: "button", className: "danger", textContent: "Remove", ariaLabel: "Remove " + d.name });
    twice(remove, () => run($("devices"), async () => {
      await api("DELETE", "/devices/" + encodeURIComponent(d.id));
      await fillDevices();
    }));
    return el("li", {}, el("div", { className: "about" },
      el("div", { className: "title", textContent: d.name }),
      el("div", { className: "sub", textContent: `${d.kind === "kobo" ? "Kobo" : "Phone"}, last seen ${when(d.last_seen_at)}` })), remove);
  }));
  if (!devices.length) $("device-list").replaceChildren(el("li", { textContent: "No devices are connected." }));
  $("koreader-sync").checked = settings.koreader_sync;
  $("opds").checked = settings.opds;
  $("audit").replaceChildren(...entries.map((e) => el("li", {
    textContent: [when(e.at), e.event.replaceAll("_", " "), e.device_name, e.address].filter(Boolean).join(" · "),
  })));
}

$("open-devices").onclick = () => {
  const dialog = $("devices");
  $("code-box").hidden = $("opds-login").hidden = true;
  $("password-form").reset();
  $("password-done").textContent = "";
  dialog.showModal();
  run(dialog, fillDevices);
};

// Secrets don't stay in the page after the dialog closes.
$("devices").addEventListener("close", () => {
  $("code").textContent = "";
  for (const dd of $("opds-login").querySelectorAll("dd")) dd.textContent = "";
});

$("add-device").onclick = () => run($("devices"), async () => {
  const { code } = await api("POST", "/device-codes");
  $("code-address").textContent = location.host;
  $("code").textContent = code;
  $("code-box").hidden = false;
});

for (const [id, key] of [["koreader-sync", "koreader_sync"], ["opds", "opds"]]) {
  $(id).onchange = (event) => run($("devices"), async () => {
    await api("PATCH", "/settings", { [key]: event.target.checked });
    await fillDevices();
  });
}

$("opds-password").onclick = () => run($("devices"), async () => {
  const login = await api("POST", "/opds-password");
  const fields = $("opds-login").querySelectorAll("dd");
  [login.url, login.username, login.password].forEach((v, i) => { fields[i].textContent = v; });
  $("opds-login").hidden = false;
});

$("password-form").onsubmit = (event) => {
  event.preventDefault();
  const form = event.target;
  run($("devices"), async () => {
    await api("POST", "/password", { new_password: form.new_password.value, remove_devices: form.remove_devices.checked });
    form.reset();
    $("password-done").textContent = "Password changed.";
    await fillDevices();
  });
};

$("sign-out").onclick = () => run($("devices"), async () => {
  await api("DELETE", "/session");
  books = [];
  query = $("search").value = "";
  rows.clear();
  $("books").replaceChildren();
  showGate(false);
});

// Start.

(async () => {
  try {
    const { needs_setup } = await send("GET", "/setup");
    if (needs_setup) return showGate(true);
    await send("GET", "/session");
    await showApp();
  } catch (e) {
    showGate(false);
    if (e.status !== 401) $("gate-error").textContent = e.message;
  }
})();
