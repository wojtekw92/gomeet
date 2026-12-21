#!/usr/bin/env node

import crypto from "node:crypto";
import fs from "node:fs/promises";
import http from "node:http";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { execFileSync, spawn } from "node:child_process";

const chromeBinary = process.env.CHROME_BIN || "google-chrome-stable";
const appPort = Number(process.env.GOMEET_BROWSER_SMOKE_PORT || (await freePort()));
const chromePort = Number(process.env.GOMEET_BROWSER_SMOKE_CHROME_PORT || (await freePort()));
const baseURL = `http://127.0.0.1:${appPort}`;
const tempDir = await fs.mkdtemp(path.join(os.tmpdir(), "gomeet-browser-smoke-"));
const processes = [];
const sockets = [];
const browserErrors = [];

process.on("SIGINT", () => shutdown(130));
process.on("SIGTERM", () => shutdown(143));

let exitCode = 0;
let page;
try {
  await startApp();
  const chrome = await startChrome();
  page = await connectPage(chrome.webSocketDebuggerUrl);

  await page.call("Page.enable");
  await disableHeadlessViewTransitions(page);
  await page.call("Runtime.enable");
  await page.call("Network.enable");
  captureBrowserErrors(page);

  await setupAdminInBrowser(page);
  await createAndEditWorkspaceEvent(page);
  await smokePublicBooking(page);
  await captureWorkspaceViews(page);
  await createPaidWorkspaceEvent(page);
  await smokePaidBookingPaymentFlow(page);
  await smokeAdminUsersPage(page);
  assertNoBrowserErrors();

  console.log("browser smoke passed");
} catch (err) {
  exitCode = 1;
  if (page) {
    await saveFailureArtifacts(page).catch((artifactErr) => console.error(artifactErr));
  }
  console.error(err);
} finally {
  await shutdown(exitCode);
}

async function checkLayout(page, view) {
  // Resizing during a cross-document CSS transition invalidates Chrome's snapshot.
  await page.eval(`document.activeViewTransition?.finished`);
  for (const width of [320, 390, 640, 768, 921, 1001, 1024, 1440]) {
    await page.call("Emulation.setDeviceMetricsOverride", { width, height: 844, deviceScaleFactor: 1, mobile: width < 768 });
    await page.eval(`new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))`);
    const overflow = await page.value(`Array.from(document.querySelectorAll('html,body,main,section,div,form,article,aside,nav,header,fieldset,label,details'))
      .filter(el => el.checkVisibility() && el.clientWidth && el.scrollWidth > el.clientWidth + 2 && !['auto','scroll'].includes(getComputedStyle(el).overflowX))
      .map(el => (el.className || el.tagName) + ':' + el.clientWidth + '/' + el.scrollWidth).join(' ')`);
    if (overflow) browserErrors.push(`${view} ${width}px: ${overflow}`);
    await assert(page, `Array.from(document.querySelectorAll('.booking-shell')).every(el => el.scrollHeight <= el.clientHeight + 1)`,
      `${view} ${width}px: booking content fits vertically`);
    if (view === "editor" && width <= 720) {
      await assert(page, `document.querySelector('[name=availability_start]').getBoundingClientRect().width >= 120`,
        `editor ${width}px: time input is visible and readable`);
    }
  }
  await page.call("Emulation.clearDeviceMetricsOverride");
}

async function captureWorkspaceViews(page) {
  const outputDir = process.env.GOMEET_BROWSER_SCREENSHOT_DIR;
  if (!outputDir) {
    return;
  }
  await fs.mkdir(outputDir, { recursive: true });
  await page.call("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  for (const view of ["upcoming", "week", "month"]) {
    await page.navigate(`${baseURL}/app/pages/default/workspace?meetings=${view}`);
    await page.waitForExpr(`document.querySelector(".scheduled-panel")`, `${view} workspace view`);
    const screenshot = await page.call("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    await fs.writeFile(path.join(outputDir, `workspace-${view}.png`), Buffer.from(screenshot.data, "base64"));
  }
  await page.navigate(`${baseURL}/app/pages/default/workspace/events/browser-smoke/edit`);
  await page.waitForExpr(`document.querySelector("form.event-config-form")`, "event editor");
  const editor = await page.call("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
  await fs.writeFile(path.join(outputDir, "event-editor.png"), Buffer.from(editor.data, "base64"));

  await page.call("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await page.navigate(`${baseURL}/app/pages/default/workspace?meetings=upcoming`);
  await page.waitForExpr(`document.querySelector(".workspace-masthead")`, "mobile workspace masthead");
  const mobileWorkspace = await page.call("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
  await fs.writeFile(path.join(outputDir, "workspace-mobile.png"), Buffer.from(mobileWorkspace.data, "base64"));
  await page.call("Emulation.clearDeviceMetricsOverride");
}

function captureBrowserErrors(page) {
  page.onEvent("Runtime.consoleAPICalled", (params) => {
    if (params.type !== "error") {
      return;
    }
    browserErrors.push(formatConsoleError(params));
  });
  page.onEvent("Runtime.exceptionThrown", (params) => {
    if (isBenignBrowserException(params.exceptionDetails)) {
      return;
    }
    browserErrors.push(formatException(params.exceptionDetails));
  });
  page.onEvent("Network.loadingFailed", (params) => {
    if (params.canceled || params.errorText === "net::ERR_ABORTED") {
      return;
    }
    browserErrors.push(`network failed: ${params.errorText || "unknown"} ${params.blockedReason || ""}`.trim());
  });
  page.onEvent("Network.responseReceived", (params) => {
    const response = params.response;
    if (response?.status >= 400) {
      browserErrors.push(`network ${response.status}: ${response.url}`);
    }
  });
}

function formatConsoleError(params) {
  const text = params.args?.map(formatRemoteObject).filter(Boolean).join(" ") || "console.error";
  return joinErrorLines(`console error: ${text}`, formatStackTrace(params.stackTrace));
}

function formatException(details) {
  if (!details) {
    return "uncaught exception: unknown";
  }

  const message = formatRemoteObject(details.exception) || details.text || "unknown";
  const location = formatExceptionLocation(details);
  const stack = formatStackTrace(details.stackTrace);
  return joinErrorLines(`uncaught exception: ${message}${location}`, stack);
}

function isBenignBrowserException(details) {
  const message = formatRemoteObject(details?.exception) || details?.text || "";
  return message === "AbortError: Transition was skipped";
}

function formatRemoteObject(arg) {
  if (!arg) {
    return "";
  }
  if (arg.description) {
    return arg.description;
  }
  if (arg.value !== undefined) {
    return String(arg.value);
  }
  if (arg.unserializableValue) {
    return arg.unserializableValue;
  }
  return arg.type || "";
}

function formatExceptionLocation(details) {
  if (!details.url) {
    return "";
  }
  return ` at ${details.url}:${details.lineNumber + 1}:${details.columnNumber + 1}`;
}

function formatStackTrace(stackTrace) {
  const frames = stackTrace?.callFrames || [];
  if (frames.length === 0) {
    return "";
  }
  return frames.map((frame) => {
    const name = frame.functionName || "<anonymous>";
    return `    at ${name} (${frame.url}:${frame.lineNumber + 1}:${frame.columnNumber + 1})`;
  }).join("\n");
}

function joinErrorLines(firstLine, stack) {
  if (!stack) {
    return firstLine;
  }
  return `${firstLine}\n${stack}`;
}

function assertNoBrowserErrors() {
  if (browserErrors.length > 0) {
    throw new Error(`browser smoke saw browser errors:\n${browserErrors.join("\n")}`);
  }
}

async function disableHeadlessViewTransitions(page) {
  await page.call("Page.addScriptToEvaluateOnNewDocument", {
    source: `
      window.addEventListener("pagereveal", event => event.viewTransition?.skipTransition());
      Object.defineProperty(Document.prototype, "startViewTransition", {
        configurable: true,
        value: undefined,
      });
    `,
  });
}

async function saveFailureArtifacts(page) {
  const htmlPath = path.join(tempDir, "failure.html");
  const screenshotPath = path.join(tempDir, "failure.png");
  const html = await page.value(`document.documentElement.outerHTML`).catch(() => "");
  if (html) {
    await fs.writeFile(htmlPath, html);
    console.error(`saved failure HTML: ${htmlPath}`);
  }
  const screenshot = await page.call("Page.captureScreenshot", { format: "png", captureBeyondViewport: true }).catch(() => null);
  if (screenshot?.data) {
    await fs.writeFile(screenshotPath, Buffer.from(screenshot.data, "base64"));
    console.error(`saved failure screenshot: ${screenshotPath}`);
  }
}

async function createPaidWorkspaceEvent(page) {
  await page.navigate(`${baseURL}/app/pages/default/workspace/events/new`);
  await page.waitForExpr(`document.querySelector("h1")?.textContent.includes("New event")`, "new paid event page");
  await page.eval(setValueExpr("input[name=name]", "Paid Browser Smoke"));
  await page.eval(setValueExpr("textarea[name=description]", "Automated paid browser smoke event"));
  await page.eval(setValueExpr("input[name=buffer_before_minutes]", "0"));
  await page.eval(setValueExpr("input[name=buffer_after_minutes]", "0"));
  await page.eval(setCheckedExpr("input[name=paid]", true));
  await page.eval(setValueExpr("input[name=price_cents]", "2500"));
  await page.eval(setValueExpr("input[name=currency]", "PLN"));
  await page.eval(setValueExpr("input[name=payment_ttl_minutes]", "60"));
  await page.eval(setValueExpr("textarea[name=payment_instructions]", "Use transfer reference BROWSER-SMOKE."));
  await page.eval(`document.querySelector("form.event-config-form").requestSubmit()`);
  await page.waitForExpr(`location.pathname === "/app/pages/default/workspace"`, "created paid event redirect");
  await page.waitForExpr(`document.body.textContent.includes("Paid Browser Smoke")`, "created paid event card");
}

async function startApp() {
  const env = Object.fromEntries(
    Object.entries(process.env).filter(([name]) => !name.startsWith("GOMEET_")),
  );
  Object.assign(env, {
    GOMEET_ENV: "development",
    GOMEET_ADDR: `127.0.0.1:${appPort}`,
    GOMEET_DB_PATH: path.join(tempDir, "gomeet-browser-smoke.db"),
    GOMEET_PUBLIC_URL: baseURL,
    GOMEET_SECURE_COOKIES: "false",
    GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL: "0s",
    GOMEET_EMAIL_WORKER_DISABLED: "true",
    GOMEET_EMAIL_WORKER_INTERVAL: "30s",
    GOMEET_EMAIL_WORKER_BATCH_SIZE: "10",
    GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT: "15m",
    GOMEET_CALENDAR_SYNC_INTERVAL: "0s",
    GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD: "24h",
    GOMEET_SMTP_HOST: "",
    GOMEET_SMTP_PORT: "",
    GOMEET_SMTP_USERNAME: "",
    GOMEET_SMTP_PASSWORD: "",
    GOMEET_SMTP_FROM: "",
  });
  // Own the server process directly. Killing `go run` can leave its child listening.
  const binary = process.env.GOMEET_BROWSER_SMOKE_BINARY || path.join(tempDir, "gomeet");
  if (!process.env.GOMEET_BROWSER_SMOKE_BINARY) {
    execFileSync("go", ["build", "-o", binary, "./cmd/gomeet"], { env, stdio: "inherit" });
  }
  const child = spawn(binary, [], { env, stdio: ["ignore", "pipe", "pipe"] });
  processes.push(child);
  child.stdout.on("data", (data) => process.stdout.write(`[app] ${data}`));
  child.stderr.on("data", (data) => process.stderr.write(`[app] ${data}`));
  child.on("exit", (code, signal) => {
    if (code !== null && code !== 0) {
      console.error(`app exited with code ${code}`);
    } else if (signal) {
      console.error(`app exited on ${signal}`);
    }
  });
  await waitFor(async () => {
    const response = await fetch(`${baseURL}/healthz`).catch(() => null);
    return response && response.ok;
  }, "app healthcheck");
}

async function startChrome() {
  const userDataDir = path.join(tempDir, "chrome-profile");
  const child = spawn(chromeBinary, [
    "--headless=new",
    "--no-first-run",
    "--no-default-browser-check",
    "--disable-background-networking",
    "--disable-gpu",
    "--no-sandbox",
    `--remote-debugging-port=${chromePort}`,
    `--user-data-dir=${userDataDir}`,
    "about:blank",
  ], { stdio: ["ignore", "ignore", "pipe"] });
  processes.push(child);
  child.stderr.on("data", (data) => process.stderr.write(`[chrome] ${data}`));

  await waitFor(async () => {
    const response = await fetch(`http://127.0.0.1:${chromePort}/json/version`).catch(() => null);
    return response && response.ok;
  }, "chrome devtools");

  const response = await fetch(`http://127.0.0.1:${chromePort}/json/list`);
  const targets = await response.json();
  const page = targets.find((target) => target.type === "page" && target.webSocketDebuggerUrl);
  if (!page) {
    throw new Error("Chrome did not expose a page target");
  }
  return page;
}

async function setupAdminInBrowser(page) {
  await page.navigate(`${baseURL}/setup`);
  await page.waitForExpr(`document.querySelector("h1")?.textContent.includes("Create the first admin")`, "setup page");
  await page.eval(setValueExpr("input[name=email]", "admin@example.com"));
  await page.eval(setValueExpr("input[name=name]", "Admin"));
  await page.eval(setValueExpr("input[name=password]", "change-me"));
  await page.eval(`document.querySelector("form").requestSubmit()`);
  await page.waitForExpr(`location.pathname === "/app/pages/default/workspace"`, "setup redirect");
  await page.waitForExpr(`document.body.textContent.includes("Workspace ready to share checklist")`, "workspace after setup");
}

async function createAndEditWorkspaceEvent(page) {
  await page.navigate(`${baseURL}/app/pages/default/workspace/events/new`);
  await page.waitForExpr(`document.querySelector("h1")?.textContent.includes("New event")`, "new event page");
  await page.eval(setValueExpr("input[name=name]", "Browser Smoke"));
  await page.eval(setValueExpr("textarea[name=description]", "Automated browser smoke event"));
  await page.eval(setValueExpr("input[name=invitee_question]", "Anything else?"));
  await page.eval(setValueExpr("textarea[name=invitee_question_default]", "Preserve this note"));
  await page.eval(setValueExpr("input[name=buffer_before_minutes]", "0"));
  await page.eval(setValueExpr("input[name=buffer_after_minutes]", "0"));
  await page.eval(`document.querySelector("form.event-config-form").requestSubmit()`);
  await page.waitForExpr(`location.pathname === "/app/pages/default/workspace"`, "created event redirect");
  await page.waitForExpr(`document.body.textContent.includes("Browser Smoke")`, "created event card");

  await page.navigate(`${baseURL}/app/pages/default/workspace/events/browser-smoke/edit`);
  await page.waitForExpr(`document.querySelector("h1")?.textContent.includes("Edit event")`, "edit event page");
  await checkLayout(page, 'editor');
  await page.eval(`document.querySelector("[data-availability-day='Monday'] [data-add-availability]").click()`);
  await page.waitForExpr(`document.querySelectorAll("[data-availability-day='Monday'] .availability-row").length === 2`, "availability range added");
  await page.eval(`document.querySelector("[data-availability-day='Monday'] .availability-row:last-child [data-remove-availability]").click()`);
  await page.waitForExpr(`document.querySelectorAll("[data-availability-day='Monday'] .availability-row").length === 1`, "availability range removed");
  await page.eval(`
    (() => {
      const toggle = document.querySelector("[data-availability-day='Saturday'] [data-availability-toggle]");
      toggle.checked = true;
      toggle.dispatchEvent(new Event("change", { bubbles: true }));
    })()
  `);
  await page.waitForExpr(`document.querySelector("[data-availability-day='Saturday']").classList.contains("is-enabled")`, "availability day enabled");
  await page.eval(`
    (() => {
      const toggle = document.querySelector("[data-availability-day='Saturday'] [data-availability-toggle]");
      toggle.checked = false;
      toggle.dispatchEvent(new Event("change", { bubbles: true }));
    })()
  `);
  await page.waitForExpr(`!document.querySelector("[data-availability-day='Saturday']").classList.contains("is-active")`, "availability day disabled");
  await page.eval(`
    (() => {
      const canvas = document.querySelector("[data-calendar-day='Saturday']");
      const rect = canvas.getBoundingClientRect();
      const startY = rect.top + 10 * 48;
      const endY = rect.top + 11 * 48;
      canvas.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, clientY: startY, pointerId: 1, pointerType: "mouse" }));
      document.dispatchEvent(new PointerEvent("pointermove", { bubbles: true, clientY: endY, pointerId: 1, pointerType: "mouse" }));
      document.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, clientY: endY, pointerId: 1, pointerType: "mouse" }));
    })()
  `);
  await page.waitForExpr(`document.querySelector("[data-availability-day='Saturday'] input[name='availability_start']")?.value === "10:00"`, "calendar drag created exact range");
  await page.waitForExpr(`document.querySelector("[data-calendar-day='Saturday'] [data-calendar-block]")`, "calendar drag created visual block");
  await page.eval(`document.querySelector("[data-calendar-day='Saturday'] [data-calendar-block]").click()`);
  await page.waitForExpr(`!document.querySelector("[data-availability-inspector]").hidden`, "calendar block inspector opened");
  await page.eval(`document.querySelector("[data-inspector-delete]").click()`);
  await page.waitForExpr(`!document.querySelector("[data-availability-day='Saturday']").classList.contains("is-active")`, "calendar block deleted");
  await page.eval(setValueExpr("textarea[name=description]", "Edited automated browser smoke event"));
  await page.eval(setValueExpr("input[name=buffer_before_minutes]", "0"));
  await page.eval(setValueExpr("input[name=buffer_after_minutes]", "0"));
  await page.eval(`document.querySelector("form.event-config-form").requestSubmit()`);
  await page.waitForExpr(`location.pathname === "/app/pages/default/workspace"`, "edited event redirect");
  await page.waitForExpr(`document.body.textContent.includes("Edited automated browser smoke event")`, "edited event card");
  await page.eval(`document.querySelectorAll('.calendar-source-add').forEach(el => el.open = true)`);
  await checkLayout(page, 'workspace');
}

async function smokePublicBooking(page) {
  const date = nextWeekday(new Date(Date.now() + 24 * 60 * 60 * 1000), 1);
  const dateText = formatDate(date);
  await page.call("Emulation.setTimezoneOverride", { timezoneId: "America/New_York" });
  await page.navigate(`${baseURL}/pages/default/events/browser-smoke?view=month&date=${dateText}`);
  await page.waitForExpr(`document.querySelector("#booking-calendar") && window.htmx && window.Alpine`, "booking page scripts");
  await page.waitForExpr(`document.querySelector("[data-booking-timezone]")?.textContent === "America/New_York"`, "invitee timezone detected");
  await checkLayout(page, 'month');
  await assert(page, `
    (() => {
      const slot = document.querySelector("input[name='start_at'][data-slot-start]");
      const label = slot?.closest("label")?.querySelector(".slot-time, .compact-slot-time");
      if (!slot || !label) return false;
      const expected = new Intl.DateTimeFormat(undefined, {
        timeZone: "America/New_York",
        hour: "2-digit",
        minute: "2-digit",
        hourCycle: "h23",
      }).format(new Date(slot.dataset.slotStart));
      return label.textContent === expected && !document.querySelector("[data-event-date-timezone]").hidden;
    })()
  `, "slot hours use invitee timezone");

  await assert(page, `
    [...document.querySelectorAll("link[href],script[src]")].every((el) => {
      const url = new URL(el.href || el.src, location.href);
      return url.origin === location.origin && url.pathname.startsWith("/ui/assets/");
    })`, "assets are served locally");
  await assert(page, `
    performance.getEntriesByType("resource").every((entry) => {
      const host = new URL(entry.name).host;
      return host === location.host && !/(unpkg|cdn\.jsdelivr|htmx\.org|alpinejs\.dev)/i.test(entry.name);
    })`, "no CDN resources loaded");

  await page.eval(`window.__gomeetSmokeMarker = "preserve-page"`);
  await page.call("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await page.eval(`document.querySelector('a.selected-day').click()`);
  await page.waitForExpr(`document.activeElement.id === 'booking-times'`, "mobile day selection moves to times");
  await clickLinkText(page, "Next month");
  await assert(page, `document.activeElement.matches('[data-calendar-heading]')`, "mobile navigation stays on calendar");
  await page.waitForExpr(`window.__gomeetSmokeMarker === "preserve-page"`, "month navigation did not reload page shell");
  await clickLinkText(page, "Previous month");
  await clickLinkText(page, "Week");
  await page.waitForExpr(`document.querySelector(".week-grid[aria-label='Available week']")`, "week view");
  await clickLinkText(page, "Next week");
  await clickLinkText(page, "Previous week");
  await clickLinkText(page, "Month");

  await page.eval(setValueExpr("input[name=customer_name]", "Ada Browser"));
  await page.eval(setValueExpr("input[name=customer_email]", "ada-browser@example.com"));
  await page.eval(setValueExpr("input[name=customer_phone]", "+48123123123"));
  await page.eval(setValueExpr("textarea[name=customer_notes]", "Keep this browser smoke note"));
  await page.eval(`document.querySelector("[data-add-guest]").click()`);
  await page.eval(setValueExpr("input[name=guest_email]", "guest-browser@example.com"));
  await clickLinkText(page, "Next month");
  await page.waitForExpr(`document.querySelector("input[name=customer_name]")?.value === "Ada Browser"`, "customer name preserved after calendar swap");
  await page.waitForExpr(`document.querySelector("input[name=guest_email]")?.value === "guest-browser@example.com"`, "guest email preserved after calendar swap");
  await clickLinkText(page, "Previous month");

  await page.navigate(`${baseURL}/pages/default/events/browser-smoke?view=week&date=${dateText}`);
  await page.waitForExpr(`document.querySelector(".week-grid[aria-label='Available week']")`, "booking week before submit");
  await checkLayout(page, 'week');
  await page.eval(setValueExpr("input[name=customer_name]", "Ada Browser"));
  await page.eval(setValueExpr("input[name=customer_email]", "ada-browser@example.com"));
  await page.eval(setValueExpr("input[name=customer_phone]", "+48123123123"));
  await page.eval(setValueExpr("textarea[name=customer_notes]", "Keep this browser smoke note"));
  await page.eval(`document.querySelector("[data-add-guest]").click()`);
  await page.eval(setValueExpr("input[name=guest_email]", "guest-browser@example.com"));
  await selectFirstSlot(page);
  await page.waitForExpr(`!document.querySelector("[data-confirmation-step]").hidden`, "slot selection confirmation shown");
  await checkLayout(page, 'confirmation');
  const selectedStart = await page.value(`document.querySelector("input[name=start_at]:checked")?.value`);
  if (!selectedStart) {
    throw new Error("selected slot value was empty");
  }
  await page.eval(`document.querySelector("form.booking-flow").requestSubmit()`);
  await page.waitForExpr(`location.pathname.startsWith("/bookings/") && location.pathname.endsWith("/success")`, "booking success redirect");
  await page.waitForExpr(`document.body.textContent.includes("You're booked")`, "booking success page");
  await checkLayout(page, 'success');

  await page.navigate(`${baseURL}/pages/default/events/browser-smoke?view=week&date=${dateText}`);
  await page.waitForExpr(`document.querySelector("#booking-calendar")`, "booking page after submit");
  await assert(page, `!document.querySelector(${JSON.stringify(`input[name=start_at][value="${selectedStart}"]`)})`, "booked slot is no longer offered");
  await page.call("Emulation.setTimezoneOverride", { timezoneId: "" });
}

async function smokePaidBookingPaymentFlow(page) {
  const date = nextWeekday(new Date(Date.now() + 24 * 60 * 60 * 1000), 1);
  const dateText = formatDate(date);
  await page.navigate(`${baseURL}/pages/default/events/paid-browser-smoke?view=week&date=${dateText}`);
  await page.waitForExpr(`document.querySelector(".week-grid[aria-label='Available week']")`, "paid booking week");
  await page.waitForExpr(`document.body.textContent.includes("Payment required")`, "paid booking copy");
  await page.eval(setValueExpr("input[name=customer_name]", "Pat Paid Browser"));
  await page.eval(setValueExpr("input[name=customer_email]", "pat-paid-browser@example.com"));
  await page.eval(setValueExpr("input[name=customer_phone]", "+48123123124"));
  await page.eval(setValueExpr("textarea[name=customer_notes]", "Paid browser smoke hold"));
  await selectFirstSlot(page);
  const selectedStart = await page.value(`document.querySelector("input[name=start_at]:checked")?.value`);
  if (!selectedStart) {
    throw new Error("selected paid slot value was empty");
  }
  await page.eval(`document.querySelector("form.booking-flow").requestSubmit()`);
  await page.waitForExpr(`location.pathname.startsWith("/bookings/") && location.pathname.endsWith("/success")`, "paid booking success redirect");
  await page.waitForExpr(`document.body.textContent.includes("Your time is held")`, "paid booking held success page");
  await page.waitForExpr(`document.body.textContent.includes("Payment status: Waiting for host confirmation")`, "paid booking pending status");
  await page.waitForExpr(`document.body.textContent.includes("Use transfer reference BROWSER-SMOKE.")`, "paid booking instructions");
  const successURL = await page.value(`location.href`);
  const managePath = await page.value(`document.querySelector(".success-actions a[href*='/manage']")?.getAttribute("href") || ""`);
  if (!managePath) {
    throw new Error("paid booking success page did not include manage link");
  }

  await page.navigate(new URL(managePath, baseURL).href);
  await page.waitForExpr(`document.body.textContent.includes("Your time is held")`, "paid manage held page");
  await page.waitForExpr(`document.body.textContent.includes("Status: Pending hold / payment: Waiting for host confirmation")`, "paid manage pending status");
  await page.waitForExpr(`document.querySelector("textarea[name=payment_reference]")`, "payment reference form");
  await page.eval(setValueExpr("textarea[name=payment_reference]", "transfer BROWSER-SMOKE-123"));
  await page.eval(`document.querySelector("form.booking-form").requestSubmit()`);
  await page.waitForExpr(`location.pathname.startsWith("/bookings/") && location.pathname.endsWith("/manage")`, "payment reference save redirect");
  await page.waitForExpr(`document.querySelector("textarea[name=payment_reference]")?.value === "transfer BROWSER-SMOKE-123"`, "payment reference saved in public manage form");

  await page.navigate(`${baseURL}/app/pages/default/workspace?meetings=week&date=${dateText}`);
  await page.waitForExpr(`document.body.textContent.includes("Pat Paid Browser")`, "paid hold visible in workspace");
  await page.waitForExpr(`document.body.textContent.includes("payment: Reference submitted, waiting for host confirmation")`, "paid hold pending in workspace");
  await page.waitForExpr(`document.body.textContent.includes("Payment reference: transfer BROWSER-SMOKE-123")`, "payment reference visible in workspace");
  const detailPath = await page.value(`document.querySelector("a.scheduled-row-link[href*='/workspace/bookings/']")?.getAttribute("href") || ""`);
  if (!detailPath) {
    throw new Error("workspace did not include booking detail link for paid hold");
  }

  await page.navigate(new URL(detailPath, baseURL).href);
  await page.waitForExpr(`document.querySelector("h1")?.textContent.includes("Booking details")`, "workspace booking detail page");
  await page.waitForExpr(`document.body.textContent.includes("Payment reference/note") && document.body.textContent.includes("transfer BROWSER-SMOKE-123")`, "booking detail payment reference");
  await page.waitForExpr(`document.body.textContent.includes("Reference submitted, waiting for host confirmation") && document.body.textContent.includes("Payment")`, "booking detail pending payment state");
  await clickButtonText(page, "Confirm payment");
  await page.waitForExpr(`location.pathname === ${JSON.stringify(new URL(detailPath, baseURL).pathname)}`, "payment confirmation redirect");
  await page.waitForExpr(`document.body.textContent.includes("Status") && document.body.textContent.includes("confirmed")`, "booking detail confirmed status");
  await page.waitForExpr(`document.body.textContent.includes("Payment") && document.body.textContent.includes("paid")`, "booking detail paid status");
  await page.waitForExpr(`!Array.from(document.querySelectorAll("button")).some((button) => button.textContent.trim() === "Confirm payment")`, "confirm payment action removed");

  await page.navigate(successURL);
  await page.waitForExpr(`document.body.textContent.includes("Your booking is confirmed")`, "paid success confirmed page");
  await page.waitForExpr(`document.body.textContent.includes("Payment status: Confirmed/paid")`, "paid success paid status");

  await page.navigate(new URL(managePath, baseURL).href);
  await page.waitForExpr(`document.body.textContent.includes("Status: Confirmed and paid / payment: Confirmed/paid")`, "paid manage confirmed state");

  await page.navigate(`${baseURL}/pages/default/events/paid-browser-smoke?view=week&date=${dateText}`);
  await page.waitForExpr(`document.querySelector("#booking-calendar")`, "paid booking page after submit");
  await assert(page, `!document.querySelector(${JSON.stringify(`input[name=start_at][value="${selectedStart}"]`)})`, "paid confirmed slot is no longer offered");
}

async function smokeAdminUsersPage(page) {
  const managedEmail = "managed-browser@example.com";
  await page.navigate(`${baseURL}/admin/users`);
  await page.waitForExpr(`document.querySelector("h1")?.textContent.includes("Users & workspaces")`, "admin users page");
  await page.waitForExpr(`document.querySelector(".admin-summary")`, "admin users summary");
  await page.waitForExpr(`document.querySelector(".admin-person-list")`, "admin users directory");
  await page.waitForExpr(`document.querySelector(".admin-workspace-card")`, "admin workspace access card");
  await assert(page, `!document.body.textContent.includes("system@gomeet.local")`, "internal system user is hidden");
  await assert(page, `document.body.textContent.includes("Global administrator")`, "global access is explicit");
  await assert(page, `document.body.textContent.includes("Role labels do not change permissions yet")`, "workspace role limitation is explicit");

  await page.eval(`document.querySelector(".admin-create-panel > summary").click()`);
  await page.eval(setValueExpr(`.admin-create-panel input[name=name]`, "Managed Browser"));
  await page.eval(setValueExpr(`.admin-create-panel input[name=email]`, managedEmail));
  await page.eval(setValueExpr(`.admin-create-panel input[name=password]`, "change-me"));
  await clickButtonText(page, "Create login user");
  await page.waitForExpr(`document.body.textContent.includes(${JSON.stringify(managedEmail)})`, "managed user created");
  await checkLayout(page, 'admin');

  await page.eval(`
    (() => {
      const row = Array.from(document.querySelectorAll(".admin-person-row")).find((item) => item.textContent.includes(${JSON.stringify(managedEmail)}));
      row.querySelector('form input[name="action"][value="set_global_access"]').form.querySelector("button").click();
    })()
  `);
  await page.waitForExpr(`Array.from(document.querySelectorAll(".admin-person-row")).some((row) => row.textContent.includes(${JSON.stringify(managedEmail)}) && row.textContent.includes("Global administrator"))`, "managed user granted global access");

  await page.eval(`
    (() => {
      const form = document.querySelector(".admin-workspace-card .admin-add-member-form");
      const select = form.querySelector('select[name="user_uid"]');
      select.value = ${JSON.stringify(managedEmail)};
      select.dispatchEvent(new Event("change", { bubbles: true }));
      form.querySelector("button").click();
    })()
  `);
  await page.waitForExpr(`Array.from(document.querySelectorAll(".admin-member-row")).some((row) => row.textContent.includes(${JSON.stringify(managedEmail)}))`, "global admin assigned to workspace");

  await page.eval(`
    (() => {
      const row = Array.from(document.querySelectorAll(".admin-person-row")).find((item) => item.textContent.includes(${JSON.stringify(managedEmail)}));
      row.querySelector('form input[name="action"][value="set_global_access"]').form.querySelector("button").click();
    })()
  `);
  await page.waitForExpr(`Array.from(document.querySelectorAll(".admin-person-row")).some((row) => row.textContent.includes(${JSON.stringify(managedEmail)}) && row.textContent.includes("Grant global access"))`, "managed user global access removed");

  await page.eval(`
    (() => {
      window.confirm = () => true;
      const row = Array.from(document.querySelectorAll(".admin-member-row")).find((item) => item.textContent.includes(${JSON.stringify(managedEmail)}));
      row.querySelector('form[data-confirm-message] button').click();
    })()
  `);
  await page.waitForExpr(`!Array.from(document.querySelectorAll(".admin-member-row")).some((row) => row.textContent.includes(${JSON.stringify(managedEmail)}))`, "managed user workspace access removed");

  await page.eval(`
    (() => {
      window.confirm = () => true;
      const row = Array.from(document.querySelectorAll(".admin-person-row")).find((item) => item.textContent.includes(${JSON.stringify(managedEmail)}));
      row.querySelector('form input[name="action"][value="remove_user"]').form.querySelector("button").click();
    })()
  `);
  await page.waitForExpr(`!document.body.textContent.includes(${JSON.stringify(managedEmail)})`, "managed user removed");

  await page.eval(`document.querySelector(".admin-new-workspace > summary").click()`);
  await page.eval(setValueExpr(`.admin-new-workspace input[name=page_name]`, "Browser Team"));
  await page.eval(setValueExpr(`.admin-new-workspace input[name=page_slug]`, "browser-team"));
  await clickButtonText(page, "Create workspace");
  await page.waitForExpr(`document.body.textContent.includes("Browser Team")`, "second workspace created");

  await page.navigate(`${baseURL}/app/pages/default/workspace`);
  await page.waitForExpr(`document.querySelector("[data-workspace-switcher]")`, "workspace switcher");
  await page.eval(`document.querySelector("[data-workspace-switcher] > summary").click()`);
  await page.eval(`document.querySelector('.workspace-switcher-menu a[href="/app/pages/browser-team/workspace"]').click()`);
  await page.waitForExpr(`location.pathname === "/app/pages/browser-team/workspace"`, "workspace switched");
  await assert(page, `document.querySelector("[data-workspace-switcher] > summary").textContent.includes("Browser Team")`, "selected workspace shown in switcher");

  await page.eval(`document.querySelector('.app-header .admin-nav a[href^="/admin/users"]').click()`);
  await page.waitForExpr(`document.querySelector("[data-admin-users-page]")`, "workspace-aware users page");
  await assert(page, `document.querySelector('.admin-nav a[href="/app/pages/browser-team/workspace"]')`, "admin navigation preserves workspace");
  await clickLinkText(page, "Workspace");
  await page.waitForExpr(`location.pathname === "/app/pages/browser-team/workspace"`, "admin returned to selected workspace");

  await page.navigate(`${baseURL}/admin/users?workspace=default`);
  await page.waitForExpr(`document.querySelector("[data-admin-users-page]")`, "admin users page restored for screenshots");

  const outputDir = process.env.GOMEET_BROWSER_SCREENSHOT_DIR;
  if (outputDir) {
    await fs.mkdir(outputDir, { recursive: true });
    await page.call("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
    await page.navigate(`${baseURL}/admin/users`);
    await page.waitForExpr(`document.querySelector(".admin-workspace-card")`, "desktop admin workspace card");
    const desktop = await page.call("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    await fs.writeFile(path.join(outputDir, "admin-users.png"), Buffer.from(desktop.data, "base64"));

    await page.call("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
    await page.navigate(`${baseURL}/admin/users`);
    await page.waitForExpr(`document.querySelector(".admin-workspace-card")`, "mobile admin workspace card");
    const mobile = await page.call("Page.captureScreenshot", { format: "png", captureBeyondViewport: true });
    await fs.writeFile(path.join(outputDir, "admin-users-mobile.png"), Buffer.from(mobile.data, "base64"));
    await page.call("Emulation.clearDeviceMetricsOverride");
  }
}

async function selectFirstSlot(page) {
  await page.waitForExpr(`document.querySelector("input[name=start_at]")`, "available slot");
  await page.eval(`
    (() => {
      const slot = document.querySelector("input[name=start_at]");
      slot.checked = true;
      slot.dispatchEvent(new Event("change", { bubbles: true }));
    })()
  `);
}

async function clickLinkText(page, text) {
  await page.waitForExpr(`Array.from(document.querySelectorAll("a,button")).some((el) => el.textContent.trim() === ${JSON.stringify(text)})`, `${text} control`);
  const calendarHTML = await page.value(`document.querySelector("#booking-calendar")?.innerHTML || ""`);
  await page.eval(`
    (() => {
      const control = Array.from(document.querySelectorAll("a,button")).find((el) => el.textContent.trim() === ${JSON.stringify(text)});
      control.click();
    })()
  `);
  if (calendarHTML) {
    await page.waitForExpr(`
      (document.querySelector("#booking-calendar")?.innerHTML || "") !== ${JSON.stringify(calendarHTML)} &&
      document.querySelectorAll(".htmx-request").length === 0
    `, `${text} calendar update`);
  }
}

async function clickButtonText(page, text) {
  await page.waitForExpr(`Array.from(document.querySelectorAll("button")).some((el) => el.textContent.trim() === ${JSON.stringify(text)})`, `${text} button`);
  await page.eval(`
    (() => {
      const button = Array.from(document.querySelectorAll("button")).find((el) => el.textContent.trim() === ${JSON.stringify(text)});
      button.click();
    })()
  `);
}

async function assert(page, expr, message) {
  const ok = await page.value(`Boolean(${expr})`);
  if (!ok) {
    throw new Error(`assertion failed: ${message}`);
  }
}

function setValueExpr(selector, value) {
  return `
    (() => {
      const field = document.querySelector(${JSON.stringify(selector)});
      if (!field) throw new Error("missing field: ${selector}");
      field.value = ${JSON.stringify(value)};
      field.dispatchEvent(new Event("input", { bubbles: true }));
      field.dispatchEvent(new Event("change", { bubbles: true }));
    })()
  `;
}

function setCheckedExpr(selector, checked) {
  return `
    (() => {
      const field = document.querySelector(${JSON.stringify(selector)});
      if (!field) throw new Error("missing field: ${selector}");
      field.checked = ${checked ? "true" : "false"};
      field.dispatchEvent(new Event("input", { bubbles: true }));
      field.dispatchEvent(new Event("change", { bubbles: true }));
    })()
  `;
}

function nextWeekday(start, weekday) {
  const date = new Date(start);
  while (date.getUTCDay() !== weekday) {
    date.setUTCDate(date.getUTCDate() + 1);
  }
  return date;
}

function formatDate(date) {
  return date.toISOString().slice(0, 10);
}

async function connectPage(webSocketDebuggerUrl) {
  const url = new URL(webSocketDebuggerUrl);
  const socket = await openWebSocket(url.hostname, Number(url.port), url.pathname + url.search);
  let nextID = 1;
  const pending = new Map();
  const eventHandlers = new Map();
  socket.onMessage = (message) => {
    const payload = JSON.parse(message);
    if (!payload.id || !pending.has(payload.id)) {
      if (payload.method && eventHandlers.has(payload.method)) {
        for (const handler of eventHandlers.get(payload.method)) {
          handler(payload.params || {});
        }
      }
      return;
    }
    const { resolve, reject } = pending.get(payload.id);
    pending.delete(payload.id);
    if (payload.error) {
      reject(new Error(payload.error.message || JSON.stringify(payload.error)));
      return;
    }
    resolve(payload.result || {});
  };

  return {
    async call(method, params = {}) {
      const id = nextID++;
      const promise = new Promise((resolve, reject) => pending.set(id, { resolve, reject }));
      socket.send(JSON.stringify({ id, method, params }));
      return promise;
    },
    onEvent(method, handler) {
      const handlers = eventHandlers.get(method) || [];
      handlers.push(handler);
      eventHandlers.set(method, handlers);
    },
    async eval(expression) {
      const result = await this.call("Runtime.evaluate", { expression, awaitPromise: true });
      if (result.exceptionDetails) {
        throw new Error(result.exceptionDetails.text || "browser evaluation failed");
      }
      return result.result;
    },
    async value(expression) {
      const result = await this.eval(expression);
      return result.value;
    },
    async navigate(url) {
      await this.call("Page.navigate", { url });
      await this.waitForExpr(`document.readyState === "complete"`, `load ${url}`);
    },
    async waitForExpr(expression, description) {
      await waitFor(async () => Boolean(await this.value(`Boolean(${expression})`).catch(() => false)), description);
    },
  };
}

async function openWebSocket(host, port, requestPath) {
  const key = crypto.randomBytes(16).toString("base64");
  const socket = net.createConnection({ host, port });
  sockets.push(socket);
  socket.setNoDelay(true);
  await new Promise((resolve, reject) => {
    socket.once("connect", resolve);
    socket.once("error", reject);
  });
  socket.write([
    `GET ${requestPath} HTTP/1.1`,
    `Host: ${host}:${port}`,
    "Upgrade: websocket",
    "Connection: Upgrade",
    `Sec-WebSocket-Key: ${key}`,
    "Sec-WebSocket-Version: 13",
    "",
    "",
  ].join("\r\n"));

  let buffer = Buffer.alloc(0);
  await new Promise((resolve, reject) => {
    const onData = (chunk) => {
      buffer = Buffer.concat([buffer, chunk]);
      const headerEnd = buffer.indexOf("\r\n\r\n");
      if (headerEnd < 0) {
        return;
      }
      const header = buffer.slice(0, headerEnd).toString("utf8");
      if (!header.startsWith("HTTP/1.1 101")) {
        reject(new Error(`websocket upgrade failed: ${header}`));
        return;
      }
      buffer = buffer.slice(headerEnd + 4);
      socket.off("data", onData);
      resolve();
    };
    socket.on("data", onData);
    socket.once("error", reject);
  });

  const ws = {
    onMessage: () => {},
    send(message) {
      socket.write(encodeWebSocketFrame(Buffer.from(message, "utf8")));
    },
  };
  socket.on("data", (chunk) => {
    buffer = Buffer.concat([buffer, chunk]);
    while (true) {
      const frame = decodeWebSocketFrame(buffer);
      if (!frame) {
        return;
      }
      buffer = buffer.slice(frame.bytesRead);
      if (frame.opcode === 1) {
        ws.onMessage(frame.payload.toString("utf8"));
      }
    }
  });
  return ws;
}

function encodeWebSocketFrame(payload) {
  const length = payload.length;
  const headerLength = length < 126 ? 6 : length <= 0xffff ? 8 : 14;
  const frame = Buffer.alloc(headerLength + length);
  frame[0] = 0x81;
  const mask = crypto.randomBytes(4);
  if (length < 126) {
    frame[1] = 0x80 | length;
    mask.copy(frame, 2);
    for (let i = 0; i < length; i++) frame[6 + i] = payload[i] ^ mask[i % 4];
    return frame;
  }
  if (length <= 0xffff) {
    frame[1] = 0x80 | 126;
    frame.writeUInt16BE(length, 2);
    mask.copy(frame, 4);
    for (let i = 0; i < length; i++) frame[8 + i] = payload[i] ^ mask[i % 4];
    return frame;
  }
  frame[1] = 0x80 | 127;
  frame.writeBigUInt64BE(BigInt(length), 2);
  mask.copy(frame, 10);
  for (let i = 0; i < length; i++) frame[14 + i] = payload[i] ^ mask[i % 4];
  return frame;
}

function decodeWebSocketFrame(buffer) {
  if (buffer.length < 2) {
    return null;
  }
  const opcode = buffer[0] & 0x0f;
  let length = buffer[1] & 0x7f;
  let offset = 2;
  if (length === 126) {
    if (buffer.length < offset + 2) return null;
    length = buffer.readUInt16BE(offset);
    offset += 2;
  } else if (length === 127) {
    if (buffer.length < offset + 8) return null;
    length = Number(buffer.readBigUInt64BE(offset));
    offset += 8;
  }
  const masked = (buffer[1] & 0x80) !== 0;
  let mask;
  if (masked) {
    if (buffer.length < offset + 4) return null;
    mask = buffer.slice(offset, offset + 4);
    offset += 4;
  }
  if (buffer.length < offset + length) {
    return null;
  }
  const payload = Buffer.from(buffer.slice(offset, offset + length));
  if (masked) {
    for (let i = 0; i < payload.length; i++) payload[i] ^= mask[i % 4];
  }
  return { opcode, payload, bytesRead: offset + length };
}

async function waitFor(check, description) {
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    if (await check()) {
      return;
    }
    await delay(100);
  }
  throw new Error(`timed out waiting for ${description}`);
}

function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function freePort() {
  const server = net.createServer();
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address();
  await new Promise((resolve) => server.close(resolve));
  return port;
}

async function cleanup() {
  for (const socket of sockets) {
    socket.destroy();
  }
  for (const child of processes.reverse()) {
    if (!child.killed) {
      child.kill("SIGTERM");
    }
  }
  await delay(300);
  if (exitCode === 0) {
    await fs.rm(tempDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  } else {
    console.error(`preserved browser smoke artifacts: ${tempDir}`);
  }
}

async function shutdown(code) {
  await cleanup();
  process.exit(code);
}
