// The provider editor's Errors and Streaming fields are lazy, so the rule
// editor adds nothing to the core script. Drafts remain untouched until a
// user changes a value; a stale import cannot draw into a different editor.
window.passErrorsBody = function(body, d, ed) {
  if (d.errorMode === "custom" && !d.retryPolicy) {
    editorError(t("The retry editor is loading. Wait a moment before saving."));
    return false;
  }
  if (d.errorMode === "custom" && window.retryPolicyCheck?.(ed, d) === false) return false;
  body.errorMode = d.errorMode || "";
  if (d.retryPolicy) body.retryPolicy = d.retryPolicy;
  return true;
};
window.passErrorsRows = function rows(at, d, p) {
  const ERR = [["", "magpie handles"], ["pass", "Pass through"], ["custom", "Custom strategy"]];
  const value = () => d.errorMode === "custom" ? "custom" : d.passErrors ? "pass" : "";
  const b = el("button", "sess-pick pass-errors");
  b.type = "button";
  b.setAttribute("aria-haspopup", "menu");
  b.setAttribute("aria-expanded", "false");
  const name = () => ERR.find(([v]) => v === value())[1];
  b.replaceChildren(el("span", "", t(name())), svg(CHEV, 11, 1.6));
  const slot = el("div", "retry-policy-slot");
  slot.hidden = true;
  const show = () => {
    slot.hidden = value() !== "custom";
    if (slot.hidden) return;
    import("./retryrules.js").then(() => {
      if (draft === d && slot.isConnected && value() === "custom") retryPolicyEditor(slot, d);
    }, statusErr);
  };
  b.onclick = (e) => {
    e.stopPropagation();
    if (b.classList.contains("open")) return closeProtoMenu();
    openProtoMenu(b, ERR.map(([v, name]) => ({ v, name })), value(), (v) => {
      d.passErrors = v === "pass";
      d.errorMode = v === "custom" ? "custom" : "";
      b.firstChild.textContent = t(name());
      show();
    }, "Errors", "sess-menu");
  };
  const [stk, scb] = tick(t("Ask the provider to stream replies"), !(d.streamOff ?? !!p?.streamOff));
  stk.classList.add("stream-off");
  scb.onchange = () => { d.streamOff = !scb.checked; };
  at.before(...field(t("Errors"), b), slot, ...field(t("Streaming"), stk, t("Off: each reply is asked for whole, and magpie streams it to the agent. For a relay whose streams hang.")));
  show();
};
