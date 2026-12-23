const past = document.getElementById("past"), now = document.getElementById("now");
const signs = { "+": "+", "-": "−", "*": "×", "/": "÷" };
const run = {
  "+": (a, b) => a + b, "-": (a, b) => a - b, "*": (a, b) => a * b, "/": (a, b) => a / b,
};

// The last state comes back when the window is opened again.
let { left, sign, text, fresh } = JSON.parse(localStorage.state || '{"left":null,"sign":"","text":"0","fresh":true}');

const short = n => Number.isFinite(n) ? String(+n.toPrecision(12)) : "Error";

function show() {
  past.textContent = sign ? `${short(left)} ${signs[sign]}` : "";
  now.textContent = text;
  localStorage.state = JSON.stringify({ left, sign, text, fresh });
}

function press(key) {
  if (text === "Error") text = "0", left = null, sign = "", fresh = true;
  if (/^[0-9]$/.test(key)) {
    text = fresh || text === "0" ? key : text + key;
    fresh = false;
  } else if (key === "." || key === ",") {
    if (fresh) text = "0";
    if (!text.includes(".")) text += ".";
    fresh = false;
  } else if (signs[key]) {
    if (sign && !fresh) text = short(run[sign](left, +text));
    if (text !== "Error") left = +text, sign = key;
    fresh = true;
  } else if (key === "Enter" || key === "=") {
    if (sign) text = short(run[sign](left, +text));
    left = null, sign = "", fresh = true;
  } else if (key === "%") {
    text = short(+text / 100), fresh = true;
  } else if (key === "Backspace") {
    text = fresh || text.length < 2 ? "0" : text.slice(0, -1);
  } else if (key === "c" || key === "Escape") {
    text = "0", left = null, sign = "", fresh = true;
  } else {
    return;
  }
  show();
}

for (const b of document.querySelectorAll("button")) b.onclick = () => { press(b.dataset.key); b.blur(); };

addEventListener("keydown", e => {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  const key = e.key === "=" ? "Enter" : e.key === "," ? "." : e.key.length === 1 ? e.key.toLowerCase() : e.key;
  const b = [...document.querySelectorAll("button")].find(b => b.dataset.key === key);
  b?.classList.add("down");
  if (b) e.preventDefault();
  press(key);
});
addEventListener("keyup", () => document.querySelectorAll(".down").forEach(b => b.classList.remove("down")));

show();
