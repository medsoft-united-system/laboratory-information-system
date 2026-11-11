"use strict";
for (const form of document.querySelectorAll("form[data-perform]")) {
  form.addEventListener("submit", () => {
    const button = form.querySelector("button[type=submit]");
    button.disabled = true;
    button.textContent = "Отправка…";
  });
}
