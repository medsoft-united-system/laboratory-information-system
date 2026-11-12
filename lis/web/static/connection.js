"use strict";
const connectionForm = document.querySelector("[data-connection-form]");
if (connectionForm) {
  const identity = connectionForm.elements.namedItem("identity");
  const key = connectionForm.elements.namedItem("apiKey");
  const field = connectionForm.querySelector("[data-key-field]");
  function updateKeyField() {
    const needsKey = connectionForm.dataset.hasKey !== "true" || identity.value !== "same";
    field.hidden = !needsKey;
    key.disabled = !needsKey;
    key.required = needsKey;
    if (!needsKey) key.value = "";
  }
  connectionForm.addEventListener("change", updateKeyField);
  updateKeyField();
}

const connectionBadge = document.querySelector("[data-connection-state]");
if (connectionBadge) {
  const labels = {online: "Онлайн", offline: "Нет связи", disconnected: "Отключено"};
  let checking = false;
  async function updateConnection() {
    if (checking || document.hidden) return;
    checking = true;
    try {
      const response = await fetch("/connection/status", {cache: "no-store", credentials: "same-origin"});
      if (!response.ok) throw new Error("status unavailable");
      const status = await response.json();
      const state = Object.hasOwn(labels, status.state) ? status.state : "offline";
      connectionBadge.dataset.state = state;
      connectionBadge.textContent = labels[state];
    } catch {
      connectionBadge.dataset.state = "offline";
      connectionBadge.textContent = "Нет связи";
    } finally {
      checking = false;
    }
  }
  updateConnection();
  setInterval(updateConnection, 15000);
  document.addEventListener("visibilitychange", updateConnection);
}
