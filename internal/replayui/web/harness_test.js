"use strict";
// Test harness for app.js: runs the real page scripts in a Node VM
// against a small fake DOM, a fetch whose responses each test resolves by
// hand, and a playback timer each test fires by hand. Only rendering, network
// and the timer are faked; every handler under test is the shipped code.

const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const read = (name) => fs.readFileSync(path.join(__dirname, name), "utf8");
// SCRIPTS are index.html's scripts in load order, so the fake page runs
// exactly the shipped page's code.
const SCRIPTS = [...read("index.html").matchAll(/<script src="([^"]+)"/g)].map((m) => m[1]);
// ELEMENT_IDS are the ids of index.html, so the fake page has exactly the
// shipped page's elements.
const ELEMENT_IDS = [...read("index.html").matchAll(/\bid="([^"]+)"/g)].map((m) => m[1]);
const DEFAULT_SPEED = "10";

class FakeElement {
  constructor(tagName, id = "") {
    this.tagName = tagName;
    this.id = id;
    this.children = [];
    this.listeners = new Map();
    this.attributes = new Map();
    this.dataset = {};
    this.className = "";
    this.textContent = "";
    this.value = "";
    this.hidden = false;
    this.disabled = false;
    this.checked = false;
  }

  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  setAttribute(name, value) { this.attributes.set(name, String(value)); }
  getAttribute(name) { return this.attributes.get(name); }

  addEventListener(type, listener) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(listener);
  }

  dispatch(type, fields = {}) {
    const event = { target: this, preventDefault() {}, ...fields };
    for (const listener of this.listeners.get(type) ?? []) listener(event);
  }

  // text is the element's own text followed by its descendants'.
  get text() {
    return [this.textContent, ...this.children.map((c) => c.text)].filter(Boolean).join(" ");
  }

  // findAll lists the descendants matching predicate, depth first.
  findAll(predicate) {
    return this.children.flatMap((c) => [...(predicate(c) ? [c] : []), ...c.findAll(predicate)]);
  }
}

// createPage runs the page with location.search = search; await settle()
// after resolving a fetch so the page's promise chain runs.
function createPage(search = "") {
  const elements = new Map(ELEMENT_IDS.map((id) => [id, new FakeElement("div", id)]));
  elements.get("speed").value = DEFAULT_SPEED;
  elements.get("replay").hidden = true;
  const requests = [];
  const timers = new Map();
  let nextTimer = 1;
  const page = {
    elements,
    requests,
    timers,
    urls: [],
    el: (id) => elements.get(id),
  };
  const context = {
    console,
    URL,
    URLSearchParams,
    document: {
      getElementById: (id) => elements.get(id) ?? null,
      createElement: (tag) => new FakeElement(tag),
      createElementNS: (_ns, tag) => new FakeElement(tag),
    },
    location: { search },
    history: { replaceState: (_state, _title, url) => page.urls.push(url) },
    fetch: (url, options) => new Promise((resolve, reject) => {
      requests.push({ url, body: JSON.parse(options.body), resolve, reject });
    }),
    setInterval: (fn, ms) => { const id = nextTimer++; timers.set(id, { fn, ms }); return id; },
    clearInterval: (id) => timers.delete(id),
  };
  vm.createContext(context);
  for (const name of SCRIPTS) vm.runInContext(read(name), context, { filename: name });
  return page;
}

// respond answers the request at index with a GraphQL body (HTTP 200), or
// with status when given.
function respond(page, index, body, status = 200) {
  page.requests[index].resolve({ ok: status === 200, status, json: async () => body });
}

// requestsFor lists the requests whose query asks for field (such as
// "replayTimeline" or "replayFantasyNight"), in order.
const requestsFor = (page, field) => page.requests.filter((r) => r.body.query.includes(`${field}(`));

// respondTo answers the n-th request asking for field, as respond does.
function respondTo(page, field, n, body, status = 200) {
  const request = requestsFor(page, field)[n];
  request.resolve({ ok: status === 200, status, json: async () => body });
}

const settle = () => new Promise((resolve) => setImmediate(resolve));

// tick fires every registered playback timer once.
function tick(page) {
  for (const timer of [...page.timers.values()]) timer.fn();
}

module.exports = { createPage, respond, respondTo, requestsFor, settle, tick };
