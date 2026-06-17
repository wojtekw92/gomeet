document.addEventListener("DOMContentLoaded", function () {
  if (window.htmx) {
    window.htmx.config.globalViewTransitions = true;
  }
});

window.bookingFlow = function (initialConfirming) {
  return {
    confirming: Boolean(initialConfirming),
    selectSlot(event) {
      const slot = event.target;
      const form = slot.closest("[data-booking-flow]");
      if (!form) {
        return;
      }
      const selectedDate = form.querySelector("[data-selected-date]");
      const selectedTime = form.querySelector("[data-selected-time]");
      if (selectedDate) {
        selectedDate.textContent = slot.dataset.slotDate || "-";
      }
      if (selectedTime) {
        selectedTime.textContent = slot.dataset.slotTime || "-";
      }
      this.confirming = true;
    },
    backToSlots() {
      this.confirming = false;
    },
  };
};

document.addEventListener("submit", async function (event) {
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
  const confirmation = form.querySelector("[data-confirmation-step]");
  if (!confirmation) {
    return;
  }

  const selectedDate = confirmation.querySelector("[data-selected-date]");
  const selectedTime = confirmation.querySelector("[data-selected-time]");
  if (selectedDate) {
    selectedDate.textContent = slot.dataset.slotDate || "-";
  }
  if (selectedTime) {
    selectedTime.textContent = slot.dataset.slotTime || "-";
  }
  confirmation.hidden = false;
  form.classList.add("is-confirming");
});

document.addEventListener("click", function (event) {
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
});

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
  const addButton = event.target.closest("[data-add-availability]");
  if (addButton) {
    const day = addButton.closest("[data-availability-day]");
    const ranges = day && day.querySelector("[data-availability-ranges]");
    if (!day || !ranges) {
      return;
    }

    const row = document.createElement("div");
    row.className = "availability-row";
    row.innerHTML = `<input type="hidden" name="availability_weekday" value="${day.dataset.availabilityDay}">
      <label class="field"><span>Start</span><input name="availability_start" placeholder="09:00"></label>
      <label class="field"><span>End</span><input name="availability_end" placeholder="17:00"></label>
      <button class="button remove-range" type="button" data-remove-availability>Remove</button>`;
    ranges.appendChild(row);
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
    row.remove();
    return;
  }

  for (const input of row.querySelectorAll("input:not([type='hidden'])")) {
    input.value = "";
  }
});
