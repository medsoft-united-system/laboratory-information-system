"use strict";
for (const form of document.querySelectorAll("form[data-perform]")) {
  const field = form.querySelector("textarea[name=value]");
  const error = form.querySelector("[data-value-error]");
  const count = form.querySelector("[data-value-count]");
  const message = "Введите результат: от 1 до 2000 Unicode-символов";
  // Unicode White_Space matches Go strings.TrimSpace; HTML maxlength counts UTF-16 instead.
  // Browser form submission serializes textarea line breaks as CRLF.
  const trimmed = () => field.value.replace(/\r\n|\r|\n/g, "\r\n").replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
  const length = () => Array.from(trimmed()).length;
  const validate = () => {
    const size = length();
    const valid = size >= 1 && size <= 2000 && !field.value.includes("\0");
    field.setCustomValidity(valid ? "" : message);
    field.setAttribute("aria-invalid", String(!valid));
    error.textContent = valid ? "" : message;
    count.textContent = `${size} / 2000`;
    return valid;
  };
  count.textContent = `${length()} / 2000`;
  field.addEventListener("input", validate);
  field.addEventListener("invalid", validate);
  form.addEventListener("submit", (event) => {
    if (!validate()) {
      event.preventDefault();
      field.reportValidity();
      return;
    }
    const button = form.querySelector("button[type=submit]");
    button.disabled = true;
    button.textContent = "Отправка…";
  });
}
