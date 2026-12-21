document.addEventListener("DOMContentLoaded", function () {
  if (window.htmx) {
    window.htmx.config.globalViewTransitions = true;
  }
  initializeAvailabilityEditor(document);
  localizeBookingTimes(document);
});

document.addEventListener("htmx:afterSettle", function () {
  initializeAvailabilityEditor(document);
  localizeBookingTimes(document);
});

let activeAvailabilityDrag = null;

window.bookingFlow = function (initialConfirming) {
  return {
    confirming: Boolean(initialConfirming),
    selectSlot(event) {
      const slot = event.target;
      const form = slot.closest("[data-booking-flow]");
      if (!form) {
        return;
      }
      updateSelectedSlotText(form, slot);
      this.confirming = true;
      this.$nextTick(() => this.$refs.confirmationHeading && this.$refs.confirmationHeading.focus());
    },
    backToSlots() {
      this.confirming = false;
      this.$nextTick(() => {
        const selected = document.querySelector("[data-booking-flow] input[name='start_at']:checked");
        if (selected) {
          selected.focus();
        }
      });
    },
  };
};

document.addEventListener("submit", async function (event) {

  const confirmationForm = event.target.closest("[data-confirm-message]");
  if (confirmationForm && !window.confirm(confirmationForm.dataset.confirmMessage)) {
    event.preventDefault();
    return;
  }

  const form = event.target.closest("[data-preview-form]");
  if (!form) {
    return;
  }

  if (window.htmx && form.hasAttribute("hx-get")) {
    return;
  }

  event.preventDefault();

  const target = document.querySelector(form.dataset.previewTarget);
  if (!target) {
    form.submit();
    return;
  }

  const url = new URL(form.dataset.previewUrl, window.location.origin);
  const data = new FormData(form);
  for (const [name, value] of data.entries()) {
    url.searchParams.set(name, value);
  }
  const response = await fetch(url, { headers: { "X-Requested-With": "fetch" } });
  if (!response.ok) {
    form.submit();
    return;
  }

  target.innerHTML = await response.text();
  window.history.replaceState(null, "", "?" + url.searchParams.toString());
});

document.addEventListener("click", async function (event) {
  const link = event.target.closest("[data-calendar-link]");
  if (!link) {
    return;
  }

  if (window.htmx && link.hasAttribute("hx-get")) {
    return;
  }

  const target = document.querySelector("#booking-calendar");
  if (!target || !link.dataset.calendarUrl) {
    return;
  }

  event.preventDefault();
  const response = await fetch(link.dataset.calendarUrl, { headers: { "X-Requested-With": "fetch" } });
  if (!response.ok) {
    window.location.href = link.href;
    return;
  }

  const html = await response.text();
  const customerFields = {};
  for (const input of target.querySelectorAll("[name='customer_name'], [name='customer_email'], [name='customer_phone'], [name='customer_notes']")) {
    customerFields[input.name] = input.value;
  }
  const guestEmails = Array.from(target.querySelectorAll("[name='guest_email']")).map((input) => input.value);

  target.innerHTML = html;
  for (const [name, value] of Object.entries(customerFields)) {
    const input = target.querySelector(`[name='${name}']`);
    if (input) {
      input.value = value;
    }
  }
  restoreGuestEmails(target, guestEmails);
  localizeBookingTimes(target);
  focusUpdatedCalendar(target, link);
  window.history.replaceState(null, "", link.href);
});

document.addEventListener("htmx:beforeRequest", function (event) {
  const link = event.detail.elt && event.detail.elt.closest("[data-calendar-link]");
  if (!link) {
    return;
  }

  const target = document.querySelector("#booking-calendar");
  if (!target) {
    return;
  }

  window.gomeetCalendarState = captureBookingFields(target);
});

document.addEventListener("htmx:afterSwap", function (event) {
  if (!event.detail.target || event.detail.target.id !== "booking-calendar") {
    return;
  }
  restoreBookingFields(event.detail.target, window.gomeetCalendarState || {});
  localizeBookingTimes(event.detail.target);
  focusUpdatedCalendar(event.detail.target, event.detail.requestConfig.elt);
});

document.addEventListener("change", function (event) {
  const slot = event.target.closest("input[name='start_at']");
  if (!slot || !slot.checked) {
    return;
  }

  const form = slot.closest("[data-booking-flow]");
  if (!form) {
    return;
  }
  updateSelectedSlotText(form, slot);
  const confirmation = form.querySelector("[data-confirmation-step]");
  if (!confirmation) {
    return;
  }
  confirmation.hidden = false;
  form.classList.add("is-confirming");
  const heading = confirmation.querySelector("#booking-details-heading");
  if (heading) {
    heading.focus();
  }
});

document.addEventListener("click", function (event) {
  const calendarBlock = event.target.closest("[data-calendar-block]");
  if (calendarBlock) {
    openAvailabilityInspector(calendarBlock);
    return;
  }

  const calendarDayToggle = event.target.closest("[data-calendar-day-toggle]");
  if (calendarDayToggle) {
    const editor = calendarDayToggle.closest("[data-event-editor]");
    const day = editor && findAvailabilityDay(editor, calendarDayToggle.dataset.calendarDayToggle);
    const toggle = day && day.querySelector("[data-availability-toggle]");
    if (toggle) {
      toggle.checked = !toggle.checked;
      toggle.dispatchEvent(new Event("change", { bubbles: true }));
    }
    return;
  }

  const inspectorDelete = event.target.closest("[data-inspector-delete]");
  if (inspectorDelete) {
    deleteInspectedAvailability(inspectorDelete.closest("[data-availability-inspector]"));
    return;
  }

  const inspectorClose = event.target.closest("[data-inspector-close]");
  if (inspectorClose) {
    closeAvailabilityInspector(inspectorClose.closest("[data-availability-inspector]"));
    return;
  }

  const backButton = event.target.closest("[data-booking-back]");
  if (!backButton) {
    return;
  }

  const form = backButton.closest("[data-booking-flow]");
  if (!form) {
    return;
  }
  form.classList.remove("is-confirming");
  const confirmation = form.querySelector("[data-confirmation-step]");
  if (confirmation) {
    confirmation.hidden = true;
  }
  const selected = form.querySelector("input[name='start_at']:checked");
  if (selected) {
    selected.focus();
  }
});

function updateSelectedSlotText(form, slot) {
  for (const target of form.querySelectorAll("[data-selected-date]")) {
    target.textContent = slot.dataset.slotDate || "-";
  }
  for (const target of form.querySelectorAll("[data-selected-time]")) {
    target.textContent = slot.dataset.slotTime || "-";
  }
}

function localizeBookingTimes(root) {
  const timezone = browserTimezone();
  if (!timezone) {
    return;
  }

  const dateFormatter = new Intl.DateTimeFormat(undefined, {
    timeZone: timezone,
    weekday: "short",
    day: "numeric",
    month: "short",
  });
  const timeFormatter = new Intl.DateTimeFormat(undefined, {
    timeZone: timezone,
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });

  for (const target of root.querySelectorAll("[data-booking-timezone]")) {
    target.textContent = timezone;
  }
  for (const copy of root.querySelectorAll("[data-event-timezone]")) {
    const note = copy.querySelector("[data-event-date-timezone]");
    if (note) {
      note.hidden = copy.dataset.eventTimezone === timezone;
    }
  }

  for (const slot of root.querySelectorAll("input[name='start_at'][data-slot-start][data-slot-end]")) {
    const start = new Date(slot.dataset.slotStart);
    const end = new Date(slot.dataset.slotEnd);
    if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime())) {
      continue;
    }

    const date = dateFormatter.format(start);
    const startTime = timeFormatter.format(start);
    const endTime = timeFormatter.format(end);
    slot.dataset.slotDate = date;
    slot.dataset.slotTime = `${startTime} - ${endTime}`;
    slot.setAttribute("aria-label", `${date}, ${startTime} to ${endTime}, ${timezone}`);

    const label = slot.closest("label");
    const startLabel = label?.querySelector(".slot-time, .compact-slot-time");
    const endLabel = label?.querySelector(".slot-end");
    if (startLabel) {
      startLabel.textContent = startTime;
    }
    if (endLabel) {
      endLabel.textContent = endTime;
    }
  }

  for (const selector of root.querySelectorAll(".day-slots")) {
    const firstSlot = selector.querySelector("input[name='start_at'][data-slot-date]");
    const heading = selector.querySelector(".calendar-head h2");
    const legend = selector.querySelector("[data-slot-legend]");
    if (firstSlot && heading) {
      heading.textContent = firstSlot.dataset.slotDate;
    }
    if (firstSlot && legend) {
      legend.textContent = `Available times for ${firstSlot.dataset.slotDate} in ${timezone}`;
    }
  }

  for (const form of root.querySelectorAll("[data-booking-flow]")) {
    const selected = form.querySelector("input[name='start_at']:checked");
    if (selected) {
      updateSelectedSlotText(form, selected);
    }
  }
}

function browserTimezone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch {
    return "";
  }
}

function focusUpdatedCalendar(target, link) {
  if (link.matches(".month-day") && window.matchMedia("(max-width: 1000px)").matches) {
    const times = target.querySelector("#booking-times");
    if (times) {
      times.focus({ preventScroll: true });
      const behavior = window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
      times.scrollIntoView({ behavior, block: "start" });
      return;
    }
  }
  const heading = target.querySelector("[data-calendar-heading]");
  if (heading) {
    heading.focus();
  }
}

document.addEventListener("click", function (event) {
  const addGuestButton = event.target.closest("[data-add-guest]");
  if (!addGuestButton) {
    return;
  }

  const form = addGuestButton.closest("[data-booking-flow]");
  const list = form && form.querySelector("[data-guest-list]");
  if (!list) {
    return;
  }
  addGuestEmailInput(list, "");
});

function restoreGuestEmails(target, guestEmails) {
  const list = target.querySelector("[data-guest-list]");
  if (!list) {
    return;
  }
  list.innerHTML = "";
  for (const email of guestEmails) {
    if (email.trim() !== "") {
      addGuestEmailInput(list, email);
    }
  }
}

function captureBookingFields(target) {
  const customerFields = {};
  for (const input of target.querySelectorAll("[name='customer_name'], [name='customer_email'], [name='customer_phone'], [name='customer_notes']")) {
    customerFields[input.name] = input.value;
  }
  return {
    customerFields,
    guestEmails: Array.from(target.querySelectorAll("[name='guest_email']")).map((input) => input.value),
  };
}

function restoreBookingFields(target, state) {
  for (const [name, value] of Object.entries(state.customerFields || {})) {
    const input = target.querySelector(`[name='${name}']`);
    if (input) {
      input.value = value;
    }
  }
  restoreGuestEmails(target, state.guestEmails || []);
}

function addGuestEmailInput(list, value) {
  const row = document.createElement("label");
  row.className = "field guest-row";
  row.innerHTML = `<span>Guest email</span><input type="email" name="guest_email" autocomplete="email">`;
  row.querySelector("input").value = value;
  list.appendChild(row);
}

document.addEventListener("click", function (event) {
  const customPreset = event.target.closest("[data-custom-preset-target]");
  if (customPreset) {
    const field = customPreset.closest(".preset-field");
    const editor = customPreset.closest("[data-event-editor]");
    field?.classList.add("show-custom");
    for (const button of field?.querySelectorAll(".preset-options button") || []) {
      const active = button === customPreset;
      button.classList.toggle("is-active", active);
      button.setAttribute("aria-pressed", active ? "true" : "false");
    }
    editor?.querySelector(`[name='${customPreset.dataset.customPresetTarget}']`)?.focus();
    return;
  }

  const preset = event.target.closest("[data-preset-target]");
  if (preset) {
    const editor = preset.closest("[data-event-editor]");
    const input = editor && editor.querySelector(`[name='${preset.dataset.presetTarget}']`);
    if (input) {
      input.value = preset.dataset.presetValue;
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.dispatchEvent(new Event("change", { bubbles: true }));
      input.focus();
    }
    return;
  }

  const addButton = event.target.closest("[data-add-availability]");
  if (addButton) {
    const day = addButton.closest("[data-availability-day]");
    const ranges = day && day.querySelector("[data-availability-ranges]");
    if (!day || !ranges) {
      return;
    }

    const lastEnd = ranges.querySelector(".availability-row:last-child input[name='availability_end']")?.value || "09:00";
    const row = availabilityRow(day.dataset.availabilityDay, lastEnd, addMinutes(lastEnd, 60));
    ranges.appendChild(row);
    const toggle = day.querySelector("[data-availability-toggle]");
    if (toggle) {
      toggle.checked = true;
    }
    refreshAvailabilityDay(day);
    row.querySelector("input[name='availability_start']")?.focus();
    return;
  }

  const removeButton = event.target.closest("[data-remove-availability]");
  if (!removeButton) {
    return;
  }

  const row = removeButton.closest(".availability-row");
  const ranges = removeButton.closest("[data-availability-ranges]");
  if (!row || !ranges) {
    return;
  }

  if (ranges.querySelectorAll(".availability-row").length > 1) {
    const previous = row.previousElementSibling;
    row.remove();
    refreshAvailabilityDay(removeButton.closest("[data-availability-day]"));
    previous?.querySelector("input[name='availability_start']")?.focus();
    return;
  }

  for (const input of row.querySelectorAll("input:not([type='hidden'])")) {
    input.value = "";
  }
  const day = removeButton.closest("[data-availability-day]");
  const toggle = day && day.querySelector("[data-availability-toggle]");
  if (toggle) {
    toggle.checked = false;
  }
  refreshAvailabilityDay(day);
  toggle?.focus();
});

document.addEventListener("change", function (event) {
  const toggle = event.target.closest("[data-availability-toggle]");
  if (!toggle) {
    return;
  }
  const day = toggle.closest("[data-availability-day]");
  if (!day) {
    return;
  }
  const ranges = day.querySelector("[data-availability-ranges]");
  if (!ranges) {
    return;
  }
  if (toggle.checked) {
    const first = ranges.querySelector(".availability-row");
    if (first) {
      const start = first.querySelector("input[name='availability_start']");
      const end = first.querySelector("input[name='availability_end']");
      if (start && !start.value) {
        start.value = "09:00";
      }
      if (end && !end.value) {
        end.value = "17:00";
      }
    }
  } else {
    const rows = Array.from(ranges.querySelectorAll(".availability-row"));
    for (const row of rows.slice(1)) {
      row.remove();
    }
    for (const input of rows[0]?.querySelectorAll("input:not([type='hidden'])") || []) {
      input.value = "";
    }
  }
  refreshAvailabilityDay(day);
});

document.addEventListener("input", function (event) {
  const inspector = event.target.closest("[data-availability-inspector]");
  if (inspector && event.target.matches("[data-inspector-start], [data-inspector-end]")) {
    updateInspectedAvailability(inspector);
    return;
  }
  const day = event.target.closest("[data-availability-day]");
  if (day && event.target.matches("input[type='time']")) {
    refreshAvailabilityDay(day);
  }
  if (event.target.matches("select[name='timezone']")) {
    const editor = event.target.closest("[data-event-editor]");
    refreshAvailabilitySummary(editor);
    updateAvailabilityCalendarTimezone(editor);
  }
  if (event.target.matches("[data-event-editor] input[type='number']")) {
    refreshPresetGroups(event.target.closest("[data-event-editor]"));
  }
});

document.addEventListener("pointerdown", function (event) {
  const canvas = event.target.closest("[data-calendar-day]");
  const finePointer = window.matchMedia("(pointer: fine)").matches || event.pointerType === "mouse";
  if (!canvas || event.target.closest("[data-calendar-block]") || !finePointer) {
    return;
  }
  const rect = canvas.getBoundingClientRect();
  const start = snapAvailabilityMinutes((event.clientY - rect.top) / 48 * 60);
  const preview = document.createElement("span");
  preview.className = "availability-calendar-preview";
  canvas.appendChild(preview);
  activeAvailabilityDrag = { canvas, weekday: canvas.dataset.calendarDay, anchor: start, start, end: Math.min(start + 60, 24 * 60 - 1), preview, invalid: false };
  updateAvailabilityDrag(event.clientY);
  event.preventDefault();
});

document.addEventListener("pointermove", function (event) {
  if (!activeAvailabilityDrag) {
    return;
  }
  updateAvailabilityDrag(event.clientY);
  event.preventDefault();
});

document.addEventListener("pointerup", function () {
  if (!activeAvailabilityDrag) {
    return;
  }
  const drag = activeAvailabilityDrag;
  activeAvailabilityDrag = null;
  drag.preview.remove();
  if (drag.invalid) {
    return;
  }
  const editor = drag.canvas.closest("[data-event-editor]");
  const day = editor && findAvailabilityDay(editor, drag.weekday);
  if (!day) {
    return;
  }
  const row = createAvailabilityRange(day, drag.start, drag.end);
  refreshAvailabilityDay(day);
  if (row) {
    openAvailabilityInspectorForRow(day, row);
  }
});

document.addEventListener("pointercancel", cancelAvailabilityDrag);

document.addEventListener("keydown", function (event) {
  if (event.key === "Escape" && activeAvailabilityDrag) {
    cancelAvailabilityDrag();
  }
});

document.addEventListener("focusin", function (event) {
  const row = event.target.closest("[data-availability-range]");
  if (!row) {
    return;
  }
  row.classList.add("is-focused");
  const day = row.closest("[data-availability-day]");
  day?.querySelector(`[data-availability-segment='${row.dataset.rangeIndex}']`)?.classList.add("is-focused");
});

document.addEventListener("focusout", function (event) {
  const row = event.target.closest("[data-availability-range]");
  if (!row || row.contains(event.relatedTarget)) {
    return;
  }
  row.classList.remove("is-focused");
  const day = row.closest("[data-availability-day]");
  day?.querySelector(`[data-availability-segment='${row.dataset.rangeIndex}']`)?.classList.remove("is-focused");
});

function initializeAvailabilityEditor(root) {
  for (const week of root.querySelectorAll("[data-availability-week]:not(.is-enhanced)")) {
    week.classList.add("is-enhanced");
    for (const day of week.querySelectorAll("[data-availability-day]")) {
      refreshAvailabilityDay(day);
    }
  }
  for (const editor of root.querySelectorAll("[data-event-editor]")) {
    refreshPresetGroups(editor);
    initializeAvailabilityCalendar(editor);
  }
}

function refreshAvailabilityDay(day) {
  if (!day) {
    return;
  }
  const toggle = day.querySelector("[data-availability-toggle]");
  const ranges = Array.from(day.querySelectorAll("[data-availability-range]"));
  const intervals = [];
  let errorText = "";
  for (const [index, row] of ranges.entries()) {
    const number = index + 1;
    row.dataset.rangeIndex = String(number);
    const badge = row.querySelector(".availability-range-number");
    if (badge) {
      badge.textContent = String(number);
    }
    const startInput = row.querySelector("input[name='availability_start']");
    const endInput = row.querySelector("input[name='availability_end']");
    const weekday = day.dataset.availabilityDay;
    if (startInput) {
      startInput.setAttribute("aria-label", `${weekday} range ${number} start time`);
    }
    if (endInput) {
      endInput.setAttribute("aria-label", `${weekday} range ${number} end time`);
    }
    const remove = row.querySelector("[data-remove-availability]");
    if (remove) {
      remove.setAttribute("aria-label", `Remove ${weekday} range ${number}`);
    }
    const start = parseTimeMinutes(startInput?.value || "");
    const end = parseTimeMinutes(endInput?.value || "");
    row.classList.remove("has-error", "has-overlap");
    for (const input of [startInput, endInput]) {
      input?.removeAttribute("aria-invalid");
    }
    if (start === null || end === null) {
      continue;
    }
    if (end <= start) {
      row.classList.add("has-error");
      startInput?.setAttribute("aria-invalid", "true");
      endInput?.setAttribute("aria-invalid", "true");
      errorText ||= `Range ${number} must end after it starts.`;
      continue;
    }
    intervals.push({ row, number, start, end, label: `${startInput.value}-${endInput.value}`, overlap: false });
  }
  for (let i = 0; i < intervals.length; i++) {
    for (let j = i + 1; j < intervals.length; j++) {
      if (intervals[i].start < intervals[j].end && intervals[i].end > intervals[j].start) {
        intervals[i].overlap = true;
        intervals[j].overlap = true;
      }
    }
  }
  for (const interval of intervals) {
    interval.row.classList.toggle("has-overlap", interval.overlap);
  }
  if (intervals.some((interval) => interval.overlap)) {
    errorText ||= "Time ranges overlap.";
  }

  const labels = intervals.map((interval) => interval.label);
  const validMinutes = intervals.filter((interval) => !interval.overlap).reduce((total, interval) => total + interval.end - interval.start, 0);
  const active = Boolean(toggle?.checked);
  const enabled = Boolean(active && labels.length > 0 && !errorText);
  day.classList.toggle("is-active", active);
  day.classList.toggle("is-enabled", enabled);
  day.dataset.availableMinutes = enabled ? String(validMinutes) : "0";
  const status = day.querySelector("[data-availability-day-status]");
  if (status) {
    status.textContent = enabled ? `${labels.join(", ")} | ${formatMinutes(validMinutes)} available` : active ? "Set valid hours" : "Unavailable";
  }
  renderAvailabilityRail(day, intervals);
  renderAvailabilityCalendarDay(day, intervals);
  const error = day.querySelector("[data-availability-error]");
  if (error) {
    error.textContent = errorText;
    error.hidden = errorText === "";
  }
  refreshAvailabilitySummary(day.closest("[data-event-editor]"));
}

function refreshAvailabilitySummary(editor) {
  if (!editor) {
    return;
  }
  const summary = editor.querySelector("[data-availability-summary]");
  if (!summary) {
    return;
  }
  const enabledDays = editor.querySelectorAll("[data-availability-day].is-enabled").length;
  const totalMinutes = Array.from(editor.querySelectorAll("[data-availability-day].is-enabled")).reduce((total, day) => total + Number(day.dataset.availableMinutes || 0), 0);
  const timezone = editor.querySelector("select[name='timezone']")?.value || "event timezone";
  summary.textContent = `${enabledDays} active ${enabledDays === 1 ? "day" : "days"} | ${formatMinutes(totalMinutes)} per week | ${timezone}`;
}

function availabilityRow(weekday, start, end) {
  const row = document.createElement("div");
  row.className = "availability-row";
  row.dataset.availabilityRange = "";
  row.innerHTML = `<input type="hidden" name="availability_weekday">
    <span class="availability-range-number" aria-hidden="true"></span>
    <label class="field"><span class="sr-only">Start time</span><input type="time" name="availability_start" step="60"></label>
    <span class="availability-to">to</span>
    <label class="field"><span class="sr-only">End time</span><input type="time" name="availability_end" step="60"></label>
    <button class="text-button remove-range" type="button" data-remove-availability>Remove</button>`;
  row.querySelector("input[name='availability_weekday']").value = weekday;
  row.querySelector("input[name='availability_start']").value = start;
  row.querySelector("input[name='availability_end']").value = end;
  return row;
}

const narrowEditor = window.matchMedia("(max-width: 720px)");
narrowEditor.addEventListener("change", () => {
  const exactEditor = document.querySelector("[data-availability-exact-editor]");
  if (narrowEditor.matches && exactEditor) exactEditor.open = true;
});

function initializeAvailabilityCalendar(editor) {
  const calendar = editor.querySelector("[data-availability-calendar]");
  if (!calendar || calendar.classList.contains("is-enhanced")) {
    return;
  }
  calendar.classList.add("is-enhanced");
  const exactEditor = editor.querySelector("[data-availability-exact-editor]");
  if (exactEditor) {
    exactEditor.open = narrowEditor.matches;
  }
  updateAvailabilityCalendarTimezone(editor);
  requestAnimationFrame(() => scrollAvailabilityCalendar(editor));
}

function renderAvailabilityCalendarDay(day, intervals) {
  const editor = day.closest("[data-event-editor]");
  const calendarDay = editor && editor.querySelector(`[data-calendar-day='${day.dataset.availabilityDay}']`);
  const dayHead = editor && editor.querySelector(`[data-calendar-day-toggle='${day.dataset.availabilityDay}']`);
  if (!calendarDay || !dayHead) {
    return;
  }
  calendarDay.classList.toggle("is-active", day.classList.contains("is-active"));
  dayHead.classList.toggle("is-active", day.classList.contains("is-active"));
  const status = dayHead.querySelector("span");
  if (status) {
    status.textContent = day.classList.contains("is-enabled") ? `${formatMinutes(Number(day.dataset.availableMinutes || 0))} available` : "Unavailable";
  }
  calendarDay.replaceChildren();
  for (const interval of intervals) {
    const block = document.createElement("button");
    block.type = "button";
    block.className = "availability-calendar-block";
    block.classList.toggle("has-overlap", interval.overlap);
    block.dataset.calendarBlock = "";
    block.dataset.weekday = day.dataset.availabilityDay;
    block.dataset.rangeIndex = String(interval.number);
    block.dataset.startMinutes = String(interval.start);
    block.dataset.endMinutes = String(interval.end);
    block.style.top = `${interval.start / 60 * 48}px`;
    block.style.height = `${Math.max((interval.end - interval.start) / 60 * 48, 18)}px`;
    block.setAttribute("aria-label", `${day.dataset.availabilityDay} availability ${interval.label}`);
    block.innerHTML = `<strong>${interval.label}</strong><span>${formatMinutes(interval.end - interval.start)}</span>`;
    calendarDay.appendChild(block);
  }
}

function updateAvailabilityCalendarTimezone(editor) {
  const timezone = editor.querySelector("select[name='timezone']")?.value || "event timezone";
  const label = editor.querySelector("[data-availability-calendar-timezone]");
  if (label) {
    label.textContent = `Times in ${timezone}`;
  }
}

function scrollAvailabilityCalendar(editor) {
  const scroll = editor.querySelector("[data-availability-calendar-scroll]");
  if (!scroll) {
    return;
  }
  const starts = Array.from(editor.querySelectorAll("input[name='availability_start']"))
    .map((input) => parseTimeMinutes(input.value))
    .filter((value) => value !== null);
  const earliest = starts.length > 0 ? Math.min(...starts) : 8 * 60;
  scroll.scrollTop = Math.max((earliest - 60) / 60 * 48, 0);
}

function findAvailabilityDay(editor, weekday) {
  return Array.from(editor.querySelectorAll("[data-availability-day]")).find((day) => day.dataset.availabilityDay === weekday) || null;
}

function updateAvailabilityDrag(clientY) {
  const drag = activeAvailabilityDrag;
  if (!drag) {
    return;
  }
  const rect = drag.canvas.getBoundingClientRect();
  const current = snapAvailabilityMinutes((clientY - rect.top) / 48 * 60);
  let start = Math.min(drag.anchor, current);
  let end = Math.max(drag.anchor, current);
  if (end - start < 15) {
    end = Math.min(start + 60, 24 * 60 - 1);
  }
  if (end <= start) {
    start = Math.max(end - 60, 0);
  }
  drag.start = start;
  drag.end = end;
  drag.invalid = calendarRangeOverlaps(drag.canvas, start, end);
  drag.preview.classList.toggle("is-invalid", drag.invalid);
  drag.preview.style.top = `${start / 60 * 48}px`;
  drag.preview.style.height = `${Math.max((end - start) / 60 * 48, 18)}px`;
  drag.preview.textContent = `${formatTimeMinutes(start)}-${formatTimeMinutes(end)}`;
}

function cancelAvailabilityDrag() {
  if (!activeAvailabilityDrag) {
    return;
  }
  activeAvailabilityDrag.preview.remove();
  activeAvailabilityDrag = null;
}

function calendarRangeOverlaps(canvas, start, end) {
  return Array.from(canvas.querySelectorAll("[data-calendar-block]")).some((block) => {
    const blockStart = Number(block.dataset.startMinutes);
    const blockEnd = Number(block.dataset.endMinutes);
    return start < blockEnd && end > blockStart;
  });
}

function createAvailabilityRange(day, start, end) {
  const ranges = day.querySelector("[data-availability-ranges]");
  if (!ranges) {
    return null;
  }
  const toggle = day.querySelector("[data-availability-toggle]");
  if (toggle) {
    toggle.checked = true;
  }
  let row = ranges.querySelector(".availability-row:only-child");
  const existingStart = row?.querySelector("input[name='availability_start']")?.value || "";
  const existingEnd = row?.querySelector("input[name='availability_end']")?.value || "";
  if (!row || existingStart || existingEnd) {
    row = availabilityRow(day.dataset.availabilityDay, formatTimeMinutes(start), formatTimeMinutes(end));
    ranges.appendChild(row);
  } else {
    row.querySelector("input[name='availability_start']").value = formatTimeMinutes(start);
    row.querySelector("input[name='availability_end']").value = formatTimeMinutes(end);
  }
  return row;
}

function openAvailabilityInspector(block) {
  const editor = block.closest("[data-event-editor]");
  const day = editor && findAvailabilityDay(editor, block.dataset.weekday);
  const row = day && day.querySelectorAll("[data-availability-range]")[Number(block.dataset.rangeIndex) - 1];
  if (day && row) {
    openAvailabilityInspectorForRow(day, row);
  }
}

function openAvailabilityInspectorForRow(day, row) {
  const inspector = day.closest("[data-event-editor]")?.querySelector("[data-availability-inspector]");
  if (!inspector) {
    return;
  }
  inspector.availabilityRow = row;
  inspector.hidden = false;
  inspector.querySelector("[data-inspector-title]").textContent = `${day.dataset.availabilityDay} hours`;
  inspector.querySelector("[data-inspector-start]").value = row.querySelector("input[name='availability_start']")?.value || "";
  inspector.querySelector("[data-inspector-end]").value = row.querySelector("input[name='availability_end']")?.value || "";
  inspector.querySelector("[data-inspector-start]").focus();
}

function updateInspectedAvailability(inspector) {
  const row = inspector.availabilityRow;
  if (!row || !row.isConnected) {
    closeAvailabilityInspector(inspector);
    return;
  }
  row.querySelector("input[name='availability_start']").value = inspector.querySelector("[data-inspector-start]").value;
  row.querySelector("input[name='availability_end']").value = inspector.querySelector("[data-inspector-end]").value;
  refreshAvailabilityDay(row.closest("[data-availability-day]"));
}

function deleteInspectedAvailability(inspector) {
  const row = inspector?.availabilityRow;
  if (!row || !row.isConnected) {
    closeAvailabilityInspector(inspector);
    return;
  }
  const day = row.closest("[data-availability-day]");
  const ranges = day.querySelector("[data-availability-ranges]");
  if (ranges.querySelectorAll(".availability-row").length > 1) {
    row.remove();
  } else {
    row.querySelector("input[name='availability_start']").value = "";
    row.querySelector("input[name='availability_end']").value = "";
    const toggle = day.querySelector("[data-availability-toggle]");
    if (toggle) {
      toggle.checked = false;
    }
  }
  refreshAvailabilityDay(day);
  closeAvailabilityInspector(inspector);
}

function closeAvailabilityInspector(inspector) {
  if (!inspector) {
    return;
  }
  inspector.hidden = true;
  inspector.availabilityRow = null;
}

function snapAvailabilityMinutes(value) {
  return Math.max(0, Math.min(Math.round(value / 15) * 15, 24 * 60 - 15));
}

function formatTimeMinutes(minutes) {
  const bounded = Math.max(0, Math.min(minutes, 24 * 60 - 1));
  return `${String(Math.floor(bounded / 60)).padStart(2, "0")}:${String(bounded % 60).padStart(2, "0")}`;
}

function addMinutes(value, minutes) {
  const [hours, mins] = value.split(":").map(Number);
  if (!Number.isFinite(hours) || !Number.isFinite(mins)) {
    return "17:00";
  }
  const total = Math.min(hours * 60 + mins + minutes, 23 * 60 + 59);
  return `${String(Math.floor(total / 60)).padStart(2, "0")}:${String(total % 60).padStart(2, "0")}`;
}

function renderAvailabilityRail(day, intervals) {
  const rail = day.querySelector("[data-availability-rail]");
  const segments = day.querySelector("[data-availability-segments]");
  if (!rail || !segments) {
    return;
  }
  rail.hidden = false;
  segments.replaceChildren();
  for (const interval of intervals) {
    const segment = document.createElement("span");
    segment.className = "availability-segment";
    segment.classList.toggle("has-overlap", interval.overlap);
    segment.dataset.availabilitySegment = String(interval.number);
    segment.style.setProperty("--range-left", `${interval.start / 14.4}%`);
    segment.style.setProperty("--range-width", `${(interval.end - interval.start) / 14.4}%`);
    segment.textContent = String(interval.number);
    segments.appendChild(segment);
  }
}

function parseTimeMinutes(value) {
  if (!/^\d{2}:\d{2}$/.test(value)) {
    return null;
  }
  const [hours, minutes] = value.split(":").map(Number);
  if (hours > 23 || minutes > 59) {
    return null;
  }
  return hours * 60 + minutes;
}

function formatMinutes(minutes) {
  const hours = Math.floor(minutes / 60);
  const remainder = minutes % 60;
  if (hours === 0) {
    return `${remainder}m`;
  }
  if (remainder === 0) {
    return `${hours}h`;
  }
  return `${hours}h ${remainder}m`;
}

function refreshPresetGroups(editor) {
  if (!editor) {
    return;
  }
  for (const group of editor.querySelectorAll("[data-preset-group]")) {
    const input = editor.querySelector(`[name='${group.dataset.presetGroup}']`);
    let hasActivePreset = false;
    for (const button of group.querySelectorAll("[data-preset-value]")) {
      const active = input && input.value === button.dataset.presetValue;
      hasActivePreset ||= Boolean(active);
      button.classList.toggle("is-active", Boolean(active));
      button.setAttribute("aria-pressed", active ? "true" : "false");
    }
    const custom = group.querySelector("[data-custom-preset-target]");
    if (custom) {
      custom.classList.toggle("is-active", !hasActivePreset);
      custom.setAttribute("aria-pressed", hasActivePreset ? "false" : "true");
    }
    const field = group.closest(".preset-field");
    field?.classList.add("is-enhanced");
    field?.classList.toggle("show-custom", !hasActivePreset);
  }
}
