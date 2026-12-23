// Drives the real page in a real browser against `babel serve --dev`.
// Covers S-9 to S-12 and S-19. Usage: BABEL_BIN=/path/to/babel node web.test.js
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtemp, mkdir } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer } from "node:http";
import { chromium } from "playwright";

const hostile = new URL("../../testdata/hostile/", import.meta.url).pathname;
const data = await mkdtemp(join(tmpdir(), "babel-e2e-"));
const port = 18000 + (process.pid % 1000);
const origin = `https://localhost:${port}`;

const server = spawn(process.env.BABEL_BIN ?? "babel", ["serve", "--dev"], {
  env: { BABEL_DATA: data, BABEL_BOOKS: join(data, "books"), BABEL_LISTEN: `127.0.0.1:${port}`, BABEL_METADATA: "off" },
});
let log = "";
const code = await new Promise((resolve, reject) => {
  server.stderr.on("data", (chunk) => {
    log += chunk;
    const m = log.match(/setup code: (\S+)/);
    if (m && log.includes("listening")) resolve(m[1]);
  });
  server.on("exit", () => reject(new Error("server stopped:\n" + log)));
});

const browser = await chromium.launch();
try {
  const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1280, height: 800 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  const outside = [], problems = [];
  context.on("request", (r) => { if (!r.url().startsWith(origin + "/")) outside.push(r.url()); });
  page.on("console", (m) => { if (m.type() === "error" && !m.text().includes("Failed to load resource")) problems.push(m.text()); });
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("dialog", (d) => { problems.push("dialog: " + d.message()); d.dismiss(); });

  const first = await page.goto(origin + "/");
  const headers = first.headers();
  assert.match(headers["content-security-policy"], /default-src 'none'.*require-trusted-types-for 'script'/);
  assert.equal(headers["cache-control"], "no-store");
  assert.equal(headers["x-content-type-options"], "nosniff");
  assert.equal(headers["strict-transport-security"], "max-age=31536000");

  // First run.
  await page.getByLabel("Setup code").fill(code);
  await page.getByLabel("Username").fill("owner");
  await page.locator("#gate-form input[name=password]").fill("correct horse battery");
  await page.getByRole("button", { name: "Create account" }).click();
  await page.getByRole("heading", { name: "In your library now" }).waitFor();

  const [cookie] = await context.cookies();
  assert.equal(cookie.name, "__Host-babel");
  assert.ok(cookie.secure && cookie.httpOnly && cookie.sameSite === "Strict" && cookie.path === "/");
  assert.equal(await page.evaluate(() => document.cookie), "");

  // The sample books of --dev arrive, then hostile titles are shown as text.
  await page.getByText("Pride and Prejudice").waitFor();
  await page.locator("#files").setInputFiles([join(hostile, "html-title.epub"), join(hostile, "script-everywhere.epub"), join(hostile, "drm-rights.epub")]);
  await page.getByText("2 books added.").waitFor();
  await page.getByText("<img src=x onerror=alert(1)>", { exact: true }).waitFor();
  await page.getByText(/drm-rights\.epub: This book is copy protected/).waitFor();
  assert.equal(await page.locator("#books img[src='x']").count(), 0);
  await page.waitForFunction(() => !document.querySelector(".waiting"));
  await page.locator("#books img.cover").first().evaluate((img) => img.decode());
  await page.evaluate(() => document.fonts.ready);
  if (process.env.SHOTS) {
    await mkdir(process.env.SHOTS, { recursive: true });
    await page.screenshot({ path: join(process.env.SHOTS, "library-light.png") });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.screenshot({ path: join(process.env.SHOTS, "library-phone.png") });
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.emulateMedia({ colorScheme: "dark" });
    await page.screenshot({ path: join(process.env.SHOTS, "library-dark.png") });
    await page.emulateMedia({ colorScheme: "light" });
  }

  // Search by title or author, and count what is there.
  await page.getByText("5 books", { exact: true }).waitFor();
  await page.getByRole("searchbox").fill("MELVILLE");
  await page.getByText("1 book found").waitFor();
  assert.equal(await page.locator("#books li").count(), 1);
  await page.getByRole("searchbox").fill("no such thing");
  await page.getByText("No book matches that.").waitFor();
  await page.getByRole("searchbox").fill("");
  await page.getByText("5 books", { exact: true }).waitFor();

  // Edit a book.
  await page.getByRole("button", { name: "Change details for Moby-Dick" }).click();
  const [book] = await Promise.all([page.waitForEvent("download"), page.getByRole("link", { name: "Download the book file" }).click()]);
  assert.match(book.suggestedFilename(), /\.epub$/);
  await page.locator("#edit-form input[name=title]").fill("Moby Dick, or the Whale");
  await page.getByRole("button", { name: "Save" }).click();
  await page.getByText("Moby Dick, or the Whale").waitFor();

  // Devices: a code, and a device that connects with it, then is removed.
  await page.getByRole("button", { name: "Devices" }).click();
  await page.getByRole("button", { name: "Add a phone or Kobo" }).click();
  const deviceCode = await page.locator("#code").filter({ hasText: "-" }).textContent();
  const connected = await context.request.post(origin + "/api/v1/devices", {
    data: { username: "owner", secret: deviceCode, kind: "kobo", name: "<b>Kobo</b>", client_version: "1" },
  });
  assert.equal(connected.status(), 201);
  const { token } = await connected.json();
  await page.locator("#devices .close").click();
  await page.getByRole("button", { name: "Devices" }).click();
  await page.getByText("<b>Kobo</b>", { exact: true }).first().waitFor();
  const remove = page.locator("#device-list button");
  await remove.click();
  await remove.click();
  await page.getByText("No devices are connected.").waitFor();
  const after = await context.request.get(origin + "/api/v1/devices/self", { headers: { Authorization: "Bearer " + token } });
  assert.equal(after.status(), 401);
  for (const [link, file] of [["Highlights and notes", "babel-highlights.zip"], ["Reading history", "babel-history.json"], ["Catalogue", "babel-catalogue.zip"]]) {
    const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("link", { name: link }).click()]);
    assert.equal(download.suggestedFilename(), file);
    assert.equal(await download.failure(), null);
  }
  await page.locator("#devices .close").click();

  // However long the library, "Choose files" stays put and only the books scroll.
  await page.evaluate(() => {
    const books = document.getElementById("books"), first = books.firstElementChild;
    for (let i = 0; i < 80; i++) books.append(first.cloneNode(true));
  });
  for (const size of [{ width: 1280, height: 800 }, { width: 390, height: 844 }, { width: 844, height: 390 }]) {
    await page.setViewportSize(size);
    const choose = page.getByRole("button", { name: "Choose files" });
    const before = await choose.boundingBox();
    const scrolled = await page.locator("main.library").evaluate((main) => { main.scrollTop = main.scrollHeight; return main.scrollTop; });
    assert.ok(scrolled > 0, "the library does not scroll");
    assert.deepEqual(await choose.boundingBox(), before, "Choose files moved");
    assert.ok(before.y >= 0 && before.y + before.height <= size.height, "Choose files is off screen");
    assert.equal(await page.evaluate(() => document.scrollingElement.scrollHeight - innerHeight), 0, "the page scrolls");
    assert.equal(await page.evaluate(() => document.scrollingElement.scrollWidth - innerWidth), 0, "the page scrolls sideways");
    if (process.env.SHOTS) {
      await page.locator("main.library").evaluate((main) => { main.scrollTop = 300; });
      await page.screenshot({ path: join(process.env.SHOTS, `scrolled-${size.width}x${size.height}.png`) });
    }
  }
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.reload();
  await page.getByRole("heading", { name: "In your library now" }).waitFor();

  if (process.env.SHOTS) {
    await page.setViewportSize({ width: 390, height: 844 });
    for (const name of ["Devices", "Change details for Jane Eyre"]) {
      const button = page.getByRole("button", { name: name === "Devices" ? name : /Change details for Pride/ });
      await button.click();
      await page.waitForTimeout(500);
      await page.screenshot({ path: join(process.env.SHOTS, `dialog-${name === "Devices" ? "devices" : "change"}.png`) });
      await page.locator("dialog[open] .close").first().click();
    }
    // An empty library.
    await page.route("**/api/v1/books?*", (route) => route.fulfill({ json: { books: [], total: 0, next: null, rejected_files: [] } }));
    for (const size of [{ width: 1280, height: 800 }, { width: 390, height: 844 }]) {
      await page.setViewportSize(size);
      await page.reload();
      await page.getByText("Nothing yet.").waitFor();
      await page.screenshot({ path: join(process.env.SHOTS, `empty-${size.width}.png`) });
    }
    await page.unroute("**/api/v1/books?*");
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.reload();
    await page.getByRole("heading", { name: "In your library now" }).waitFor();
  }

  // A page from another site can't act with the owner's cookie (S-10).
  const other = createServer((_, res) => { res.setHeader("Content-Type", "text/html"); res.end("<p>other site</p>"); });
  await new Promise((r) => other.listen(0, "127.0.0.1", r));
  const evil = await context.newPage();
  await evil.goto(`http://127.0.0.1:${other.address().port}/`);
  const [attempt] = await Promise.all([
    evil.waitForResponse((r) => r.url().startsWith(origin)),
    evil.evaluate((url) => {
      const form = Object.assign(document.createElement("form"), { method: "post", action: url, enctype: "text/plain" });
      document.body.append(form);
      form.submit();
    }, origin + "/api/v1/device-codes"),
  ]);
  assert.ok([401, 403].includes(attempt.status()), "cross-site request got " + attempt.status());
  await evil.close();
  other.close();
  outside.splice(0, outside.length, ...outside.filter((u) => !u.startsWith("http://127.0.0.1:")));

  // Sign out, sign in, and a narrow screen.
  await page.getByRole("button", { name: "Devices" }).click();
  await page.getByRole("button", { name: "Sign out" }).click();
  await page.getByRole("heading", { name: "Sign in" }).waitFor();
  await page.getByLabel("Username").fill("owner");
  await page.locator("#gate-form input[name=password]").fill("correct horse battery");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.getByText("Moby Dick, or the Whale").waitFor();
  await page.setViewportSize({ width: 390, height: 800 });
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), "page scrolls sideways");

  assert.deepEqual(outside, [], "requests left the origin");
  assert.deepEqual(problems, []);
  console.log("web: all checks passed");
} finally {
  await browser.close();
  server.kill();
}
