// A feature phone on the ambulance dispatch option: a USSD screen and
// keypad on the Sauti code, the network's USSD push for a request (M3, M8,
// M11, M12, M18, M19), and the SMS inbox with a reply box for the reply
// codes the SMS fallback carries. Every key goes to POST /api/ems/ussd or
// /api/ems/sms, so a scenario and a person drive it the same way.
import { h, clock } from "../dom.js";

export const READ_MS = 600;
export const KEY_MS = 110;

export function sleep(ms, signal) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) { reject(signal.reason); return; }
    const t = setTimeout(resolve, ms);
    signal?.addEventListener("abort", () => { clearTimeout(t); reject(signal.reason); }, { once: true });
  });
}

export class FeaturePhone {
  // ctx: api(method, path, body), code(), live(), locked(id), simClock(at).
  constructor(mount, ctx) {
    this.ctx = ctx;
    this.a = null;
    this.mode = "idle"; // idle | con | end
    this.session = "";
    this.screen = "";
    this.busy = false;
    this.push = 0; // the offer whose USSD push is on screen
    this.dismissed = new Set();
    this.gen = 0;
    const id = "ems-in-" + Math.random().toString(36).slice(2, 8);
    this.meta = h("span", { class: "screen-meta" });
    this.text = h("p", { class: "screen-text", "aria-live": "polite", "aria-atomic": "true" });
    this.note = h("p", { class: "screen-note", role: "alert", hidden: true });
    this.label = h("label", { class: "screen-meta", for: id, text: "Number to dial" });
    this.input = h("input", { id, class: "screen-input", autocomplete: "off", spellcheck: "false", maxlength: "32", inputmode: "tel",
      onkeydown: (e) => {
        if (e.key === "Enter") { e.preventDefault(); this.primary(); }
        if (e.key === "Escape") { e.preventDefault(); this.end(); }
      } });
    this.callBtn = h("button", { type: "button", class: "key-call", onclick: () => this.primary() });
    this.endBtn = h("button", { type: "button", class: "key-end", text: "End", onclick: () => this.end() });
    this.keypad = h("div", { class: "keypad", role: "group", "aria-label": "Keypad" },
      ["1", "2", "3", "4", "5", "6", "7", "8", "9", "*", "0", "#"].map((k) => h("button", { type: "button", text: k, "aria-label": { "*": "Star", "#": "Hash" }[k] || k,
        onclick: () => this.pressKey(k) })));
    this.quick = h("button", { type: "button", class: "quick", onclick: () => this.dial() });
    this.name = h("span", { class: "phone-name" });
    this.num = h("span", { class: "phone-num" });
    this.root = h("article", { class: "phone" }, h("div", { class: "phone-head" }, this.name, this.num),
      h("div", { class: "screen" }, this.meta, this.text, this.note, this.label, this.input),
      h("div", { class: "soft" }, this.callBtn, this.endBtn), this.keypad, this.quick);
    // The SMS inbox, and a reply to Sauti.
    this.count = h("span", { class: "inbox-count" });
    this.msgs = h("ol", { class: "msgs" });
    this.empty = h("p", { class: "empty", text: "No messages yet." });
    const rid = id + "-sms";
    this.reply = h("input", { id: rid, class: "sms-reply-input", maxlength: "20", inputmode: "numeric", autocomplete: "off", placeholder: "1",
      onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); this.sendSMS(); } } });
    this.replyBtn = h("button", { type: "button", class: "inbox-clear", text: "Send SMS", onclick: () => this.sendSMS() });
    this.replyNote = h("p", { class: "sms-reply-note", role: "status" });
    this.inbox = h("section", { class: "inbox", "aria-label": "SMS inbox" },
      h("div", { class: "inbox-head" }, h("h3", {}, "SMS inbox", this.count)),
      h("div", { class: "sms-reply" }, h("label", { for: rid, text: "Reply to Sauti by SMS" }), this.reply, this.replyBtn), this.replyNote,
      this.empty, this.msgs);
    this.lock = h("p", { class: "phone-lock", hidden: true });
    mount.replaceChildren(this.lock, this.root, this.inbox);
    this.render();
  }

  setActor(a) {
    if (this.a && a && this.a.id === a.id) { this.a = a; this.render(); return; }
    this.a = a;
    this.gen++;
    this.mode = "idle";
    this.session = "";
    this.push = 0;
    this.input.value = "";
    this.replyNote.textContent = "";
    this.render();
  }

  locked() { return this.a ? this.ctx.locked(this.a.id) : ""; }

  pressKey(k) {
    if (this.mode === "end" || this.locked()) return;
    this.input.value += k;
    this.input.focus();
  }

  primary() {
    if (this.busy || !this.a || !this.ctx.live() || this.locked()) return;
    if (this.mode === "idle") this.dial(this.input.value.trim());
    else if (this.mode === "con") this.send(this.input.value.trim());
    else this.end();
  }

  end() {
    if (this.locked()) return;
    if (this.push) this.dismissed.add(this.push);
    this.push = 0;
    this.gen++;
    this.mode = "idle";
    this.session = "";
    this.note.hidden = true;
    this.render();
  }

  async dial(code) {
    if (!this.a || this.busy) return { status: 0, data: { error: "The phone is busy." } };
    if (code && code !== this.ctx.code()) {
      this.show(200, { text: "Connection problem or invalid MMI code.", end: true });
      return { status: 0, data: { error: "invalid code" } };
    }
    this.session = "";
    return this.send("");
  }

  async send(input) {
    const gen = this.gen;
    this.busy = true;
    this.note.hidden = true;
    this.render();
    const r = await this.ctx.api("POST", "api/ems/ussd", { actor: this.a.id, session: this.session, input });
    this.busy = false;
    if (gen !== this.gen) { this.render(); return r; }
    this.show(r.status, r.data);
    return r;
  }

  show(status, data) {
    if (status === 200) {
      this.mode = data.end ? "end" : "con";
      this.session = data.session || "";
      if (!this.session.startsWith("push:")) this.push = 0;
      if (data.end) { if (this.push) this.dismissed.add(this.push); this.push = 0; }
      this.screen = data.text || "";
      this.input.value = "";
    } else {
      this.note.textContent = data.error || "Something went wrong.";
      this.note.hidden = false;
    }
    this.render();
  }

  // type shows keys going in, as a person presses them (scenarios).
  async type(keys, signal) {
    const gen = this.gen;
    this.input.value = "";
    await sleep(READ_MS, signal);
    for (const k of keys) {
      if (gen !== this.gen) return;
      this.input.value += k;
      await sleep(KEY_MS, signal);
    }
  }

  async sendSMS(text) {
    const t = (text ?? this.reply.value).trim();
    if (!t || !this.a || this.locked() && text === undefined) return null;
    const r = await this.ctx.api("POST", "api/ems/sms", { actor: this.a.id, text: t });
    this.reply.value = "";
    this.replyNote.textContent = r.status === 200 ? "" : (r.data.error || "Not sent.");
    return r;
  }

  // showPush puts a request's open USSD push on the screen (scenarios).
  showPush(id) {
    this.gen++;
    this.mode = "idle";
    this.session = "";
    this.push = 0;
    this.dismissed.delete(id);
    this.refresh();
  }

  // refresh puts a request's USSD push on an idle screen, and takes a push
  // that has lapsed or been answered elsewhere off it.
  refresh() {
    if (!this.a) return;
    const o = (this.a.offers || []).find((x) => x.push);
    if (this.push && this.mode === "con" && (!o || o.id !== this.push)) {
      this.push = 0;
      this.mode = "idle";
      this.session = "";
      this.note.textContent = "The USSD session from Sauti has ended. The SMS has the reply codes; or dial " + this.ctx.code() + ".";
      this.note.hidden = false;
    } else if (o && this.mode === "idle" && !this.busy && !this.dismissed.has(o.id)) {
      this.push = o.id;
      this.mode = "con";
      this.session = "push:" + o.id;
      this.screen = o.text + "\n" + o.options.map((x) => x.key + " " + x.label).join("\n");
    }
    this.render();
  }

  render() {
    const a = this.a;
    this.name.textContent = a ? a.label : "…";
    this.num.textContent = a ? a.phone : "";
    this.root.setAttribute("aria-label", a ? a.label + "'s feature phone" : "Feature phone");
    this.quick.textContent = "Dial " + this.ctx.code();
    const idle = this.mode === "idle";
    if (idle) {
      this.meta.textContent = a ? (a.kind === "caller" ? "Ready" : "Ready · " + a.status) : "Ready";
      this.text.textContent = a?.kind === "caller" ? `Dial ${this.ctx.code()}\nto report an emergency.` : `Dial ${this.ctx.code()}\nfor your Sauti menu.`;
      this.label.textContent = "Number to dial";
    } else {
      this.meta.textContent = this.mode === "con" ? (this.push ? "USSD from Sauti" : "USSD") : "USSD, session ended";
      this.text.textContent = this.screen;
      this.label.textContent = "Reply";
    }
    const lock = this.locked();
    this.lock.textContent = lock || "";
    this.lock.hidden = !lock;
    this.root.classList.toggle("driven", Boolean(lock));
    this.label.hidden = this.input.hidden = this.mode === "end";
    this.callBtn.textContent = idle ? "Call" : this.mode === "con" ? "Send" : "OK";
    const off = this.busy || !a || !this.ctx.live() || Boolean(lock);
    for (const b of [this.callBtn, this.endBtn, this.quick, ...this.keypad.children]) b.disabled = off;
    this.input.disabled = off;
    this.quick.hidden = !idle;
    const sms = (a?.inbox || []).filter((m) => m.channel === "sms" || m.channel === "sms-out");
    this.count.textContent = sms.length ? `(${sms.length})` : "";
    this.empty.hidden = sms.length > 0;
    const canReply = a && a.kind !== "caller";
    this.reply.parentElement.hidden = !canReply;
    this.reply.disabled = this.replyBtn.disabled = !canReply || !this.ctx.live() || Boolean(lock);
    const key = sms.map((m) => m.seq).join(",");
    if (key !== this.msgKey) {
      const fresh = this.msgKey !== undefined && sms.length && !this.msgKey.split(",").includes(String(sms[sms.length - 1].seq));
      this.msgKey = key;
      this.msgs.replaceChildren(...sms.slice().reverse().map((m, i) => h("li", { class: (m.channel === "sms-out" ? "out" : "") + (fresh && i === 0 ? " new" : "") },
        h("time", { datetime: m.at, text: (m.channel === "sms-out" ? "You, " : "") + this.ctx.simClock(m.at) + (m.id ? " · " + m.id : "") }),
        h("p", { text: m.text }))));
    }
  }
}

export { clock };
