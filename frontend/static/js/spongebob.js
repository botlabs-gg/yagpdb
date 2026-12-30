lastLoc = window.location.pathname;
lastHash = window.location.hash;
$(function () {

	$("#loading-overlay").addClass("hidden");

	if (visibleURL) {
		console.log("Should navigate to", visibleURL);
		window.history.replaceState("", "", visibleURL);
	}

	addListeners();
	initPlugins(false);

	window.onpopstate = function (evt, a) {
		var shouldNav;
		console.log(window.location.pathname);
		console.log(lastLoc);
		if (window.location.pathname !== lastLoc) {
			shouldNav = true;
		} else {
			shouldNav = false;
		}

		console.log("Popped state", shouldNav, evt, evt.path);
		if (shouldNav) {
			navigate(window.location.pathname, "GET", null, false)
		}
		// Handle the back (or forward) buttons here
		// Will NOT handle refresh, use onbeforeunload for this.
	};

	if (window.location.hash) {
		navigateToAnchor(window.location.hash);
	}

	updateSelectedMenuItem(window.location.pathname);


	// Update all dropdowns
	// $(".btn-group .dropdown-menu").dropdownUpdate();
})

var currentlyLoading = false;
function navigate(url, method, data, updateHistory, maintainScroll, alertsOnly, cb) {
	if (currentlyLoading) { return; }
	closeSidebar();

	var scrollBeforeNav = document.documentElement.scrollTop;

	$("#loading-overlay").removeClass("hidden");
	// $("#main-content").html('<div class="loader">Loading...</div>');

	currentlyLoading = true;
	var evt = new CustomEvent('customnavigate', { url: url });
	window.dispatchEvent(evt);

	if (url[0] !== "/") {
		url = window.location.pathname + url;
	}

	console.log("Navigating to " + url);
	var shownURL = url;
	// The fragment never reaches the server, so the partial param has to go before it
	var hashIndex = url.indexOf("#");
	if (hashIndex !== -1) {
		url = url.slice(0, hashIndex);
	}
	var shownPath = url;
	// Add the partial param
	var index = url.indexOf("?")
	if (index !== -1) {
		url += "&partial=1"
	} else {
		url += "?partial=1"
	}

	if (alertsOnly) {
		url += "&alertsonly=1"
	}

	PNotify.removeAll();

	updateSelectedMenuItem(url);

	let req = new XMLHttpRequest();
	req.addEventListener("load", function () {
		currentlyLoading = false;
		if (this.status !== 200 && this.status !== 400) {
			window.location.href = '/';
			return;
		} else if (this.status === 400) {
			alertsOnly = true;
		}
		let success = this.status === 200;

		if (updateHistory) {
			window.history.pushState("", "", shownURL);
		}
		lastLoc = shownPath;
		lastHash = window.location.hash;

		if (alertsOnly) {
			showAlerts(this.responseText)
			$("#loading-overlay").addClass("hidden");
			if (cb)
				cb(success);
			return
		}

		$("#main-content").html(this.responseText);

		initPlugins(true);
		$(document.body).trigger('ready');

		if (typeof ga !== 'undefined') {
			ga('send', 'pageview', window.location.pathname);
			console.log("Sent pageview")
		}

		if (maintainScroll)
			document.documentElement.scrollTop = scrollBeforeNav;

		$("#loading-overlay").addClass("hidden");

		if (cb)
			cb(success);
	});

	req.addEventListener("error", function () {
		window.location.href = '/';
		currentlyLoading = false;
	});

	req.open(method, url);
	req.setRequestHeader('Cache-Control', 'no-cache');

	if (data) {
		req.setRequestHeader("content-type", "application/x-www-form-urlencoded");
		req.send(data);
	} else {
		req.send();
	}
}

var lastAlertsHadError = false;
function showAlerts(alertsJson) {
	var alerts = JSON.parse(alertsJson);
	lastAlertsHadError = !!alerts && alerts.some(function (a) { return a.Style === "danger"; });
	if (!alerts) return;

	const stack_bar_top = { "dir1": "down", "dir2": "right", "push": "top", "spacing1": 0, "spacing2": 0 };

	for (var i = 0; i < alerts.length; i++) {
		var alert = alerts[i];

		var notice;
		if (alert.Style === "success") {
			notice = new PNotify({
				title: alert.MessageHTML || alert.Message,
				title_escape: !alert.MessageHTML,
				text: "(Click to dismiss)",
				type: 'success',
				addclass: 'stack-bar-top click-2-close',
				stack: stack_bar_top,
				width: "100%",
				delay: 2000,
				buttons: {
					closer: false,
					sticker: false
				}
			});
		} else if (alert.Style === "danger") {
			notice = new PNotify({
				title: alert.MessageHTML || alert.Message,
				title_escape: !alert.MessageHTML,
				text: "Read the docs and contact support if you don't know what went wrong.\n(Click to dismiss)",
				type: 'error',
				addclass: 'stack-bar-top click-2-close',
				stack: stack_bar_top,
				width: "100%",
				hide: false,
				buttons: {
					closer: false,
					sticker: false
				}
			});
		} else {
			continue;
		}

		(function () {
			var noticeCop = notice;
			noticeCop.get().click(function () {
				noticeCop.remove();
			});
		})()
	}
}

function closeSidebar() {
	document.documentElement.classList.remove("sidebar-left-opened");

	$(window).trigger("sidebar-left-opened", {
		added: false,
		removed: true
	});
}

// Automatically marks the the menu entry corresponding with our active page as active
function updateSelectedMenuItem(pathname) {
	// Collapse all nav parents first
	var navParents = document.querySelectorAll("#menu .nav-parent");
	for (var i = 0; i < navParents.length; i++) {
		navParents[i].classList.remove("nav-expanded", "nav-active");
	}

	// Then update the nav links
	var navLinks = document.querySelectorAll("#menu .nav-link")

	var bestMatch = -1;
	var bestMatchLength = 0;
	for (var i = 0; i < navLinks.length; i++) {
		var href = navLinks[i].attributes.getNamedItem("href").value;
		if (pathname.indexOf(href) !== -1) {
			if (href.length > bestMatchLength) {
				bestMatch = i;
				bestMatchLength = href.length
			}
		}

		navLinks[i].parentElement.classList.remove("nav-active");
	}

	if (bestMatch !== -1) {
		var collapseParent = navLinks[bestMatch].parentElement.parentElement.parentElement;
		if (collapseParent.classList.contains("nav-parent")) {
			collapseParent.classList.add("nav-expanded", "nav-active");
		}

		navLinks[bestMatch].parentElement.classList.add("nav-active");
	}
}

function addAlert(kind, msg, id) {
	const alert = $(`<div/>`);
	if (id !== undefined) alert.prop("id", id)
	alert.addClass("row").append(
		$("<div/>").addClass("col-lg-12").append(
			$("<div/>").addClass("alert alert-" + kind).text(msg)
		)
	).appendTo("#alerts");
}

function addAlertHTML(kind, msg, id) {
	const alert = $(`<div/>`);
	if (id !== undefined) alert.prop("id", id)
	alert.addClass("row").append(
		$("<div/>").addClass("col-lg-12").append(
			$("<div/>").addClass("alert alert-" + kind).html(msg)
		)
	).appendTo("#alerts");
}

function clearAlerts() {
	$("#alerts").empty();
}

function addListeners() {
	////////////////////////////////////////
	// Async partial page loading handling
	///////////////////////////////////////

	formSubmissionEvents();

	$(document).on("click", '[data-partial-load]', function (event) {
		console.log("Clicked the link");
		event.preventDefault();

		if (currentlyLoading) { return; }

		let url = $(this).attr("href");
		guardUnsavedNavigation(function () {
			navigate(url, "GET", null, true);
		});
	});

	$(document).on("click", '[data-toggle="popover"]', function (evt) {
		$('[data-toggle="popover"]').each(function (i, elem) {
			// console.log(elem, elem == evt.target);
			if (evt.currentTarget == elem) {
				return;
			}
			$(elem).popover('hide');
		})
	});

	$(document).on("click", 'a[href^="#"]', function (e) {
		//e.preventDefault();

		navigateToAnchor($.attr(this, "href"));
	})

	$(document).on('click', '.modal-dismiss', function (e) {
		e.preventDefault();
		$.magnificPopup.close();
	});

	$(window).on("sidebar-left-toggle", function (evt, data) {
		window.localStorage.setItem("sidebar_collapsed", !data.removed);
		document.cookie = "sidebar_collapsed=" + data.added + "; max-age=3153600000; path=/"
	})
}

// Initializes plugins such as multiselect, we have to do this on the new elements each time we load a partial page
function initPlugins(partial) {
	var selectorPrefix = "";
	if (partial) {
		selectorPrefix = "#main-content ";
	}

	$(selectorPrefix + '[data-toggle="popover"]').popover()
	$(selectorPrefix + '[data-toggle="tooltip"]').tooltip();

	// On phones the tab row scrolls, so bring the active tab into view.
	$(selectorPrefix + '.tabs .nav-tabs').each(function () {
		var active = $(this).find('.nav-link.active')[0];
		if (!active || this.scrollWidth <= this.clientWidth) return;
		var row = this.getBoundingClientRect(), tab = active.getBoundingClientRect();
		this.scrollLeft += (tab.left - row.left) - (row.width - tab.width) / 2;
	});

	$('.entry:not(:last-of-type) .btn-add')
		.removeClass('btn-add').addClass('btn-remove')
		.removeClass('btn-success').addClass('btn-danger')
		.html('<i class="fas fa-minus"></i>')
		.attr('noconfirm', 'true');

	// The utility that checks wether the bot has permissions to send messages in the selected channel
	channelRequirepermsDropdown(selectorPrefix);
	yagInitSelect2(selectorPrefix)
	yagInitMultiSelect(selectorPrefix)
	yagInitAutosize(selectorPrefix);
	yagInitUnsavedForms(selectorPrefix)
	yagInitTestForms(selectorPrefix)

	$(selectorPrefix + '.modal-basic').magnificPopup({
		type: 'inline',
		preloader: false,
		modal: true
	});
}

var discordPermissions = {
	read: {
		name: "Read Messages",
		perm: BigInt(0x400),
	},
	send: {
		name: "Send Messages",
		perm: BigInt(0x800),
	},
	embed: {
		name: "Embed Links",
		perm: BigInt(0x4000),
	},
}
var cachedChannelPerms = {};
function channelRequirepermsDropdown(prefix) {
	var dropdowns = $(prefix + "select[data-requireperms-send]");
	dropdowns.each(function (i, rawElem) {
		trackChannelDropdown($(rawElem), [discordPermissions.read, discordPermissions.send]);
	});

	var dropdownsLinks = $(prefix + "select[data-requireperms-embed]");
	dropdownsLinks.each(function (i, rawElem) {
		trackChannelDropdown($(rawElem), [discordPermissions.read, discordPermissions.send, discordPermissions.embed]);
	});
}

function trackChannelDropdown(dropdown, perms) {
	var currentElem = $('<p class="form-control-static">Checking channel permissions for bot...</p>');
	dropdown.after(currentElem);

	dropdown.on("change", function () {
		check();
	})

	function check() {
		currentElem.text("Checking channel permissions for bot...");
		currentElem.removeClass("text-success", "text-danger");
		var currentSelected = dropdown.val();
		if (!currentSelected) {
			currentElem.text("");
		} else {
			validateChannelDropdown(dropdown, currentElem, currentSelected, perms);
		}
	}
	check();
}

function validateChannelDropdown(dropdown, currentElem, channel, perms) {
	// Expire after 5 seconds
	if (cachedChannelPerms[channel] && (!cachedChannelPerms[channel].lastChecked || Date.now() - cachedChannelPerms[channel].lastChecked < 5000)) {
		var obj = cachedChannelPerms[channel];
		if (obj.fetching) {
			window.setTimeout(function () {
				validateChannelDropdown(dropdown, currentElem, channel, perms);
			}, 1000)
		} else {
			check(cachedChannelPerms[channel].perms);
		}
	} else {
		cachedChannelPerms[channel] = { fetching: true };
		createRequest("GET", "/api/" + CURRENT_GUILDID + "/channelperms/" + channel, null, function () {
			console.log(this);
			cachedChannelPerms[channel].fetching = false;
			if (this.status != 200) {
				currentElem.addClass("text-danger");
				currentElem.removeClass("text-success");

				if (this.responseText) {
					var decoded = JSON.parse(this.responseText);
					if (decoded.message) {
						currentElem.text(decoded.message);
					} else {
						currentElem.text("Couldn't check permissions :(");
					}
				} else {
					currentElem.text("Couldn't check permissions :(");
				}
				cachedChannelPerms[channel] = null;
				return;
			}

			var channelPerms = BigInt(this.responseText);
			cachedChannelPerms[channel].perms = channelPerms;
			cachedChannelPerms[channel].lastChecked = Date.now();

			check(channelPerms);
		})
	}

	function check(channelPerms) {
		var missing = [];
		for (var i in perms) {
			var p = perms[i];
			if ((channelPerms & p.perm) != p.perm) {
				missing.push(p.name);
			}
		}

		if (missing.length < 1) {
			// Has perms
			currentElem.removeClass("text-danger");
			currentElem.addClass("text-success");
			currentElem.text("");
		} else {
			currentElem.addClass("text-danger");
			currentElem.removeClass("text-success");

			currentElem.text("Missing " + missing.join(", "));
		}
	}
}

function formSubmissionEvents() {

	function dangerButtonClick(evt) {
		var target = $(evt.target);
		if (target.prop("tagName") !== "BUTTON") {
			target = target.parents("button");
			if (!target) {
				return
			}
		}

		if (target.attr("noconfirm") !== undefined) {
			return;
		}

		if (target.attr("noconfirm")) {
			return
		}

		if (target.attr("formaction")) {
			return;
		}

		if (!confirm("Are you sure you want to do this?")) {
			evt.preventDefault(true);
			evt.stopImmediatePropagation();
		}
	}

	$(document).on("click", ".btn-danger", dangerButtonClick);
	$(document).on("click", ".delete-button", dangerButtonClick);

	function getRandomInt(min, max) {
		min = Math.ceil(min);
		max = Math.floor(max);
		return Math.floor(Math.random() * (max - min)) + min;
	}


	$(document).on("submit", '[data-async-form]', function (event) {
		event.preventDefault();

		var action = $(event.target).attr("action");
		if (!action) {
			action = window.location.pathname;
		}

		var submitter = event.originalEvent && event.originalEvent.submitter;
		// pressing enter submits as the first submit button, which may be a test button, but this is a save
		if (submitter && $(submitter).attr("data-template-test") !== undefined) {
			submitter = undefined;
		}
		submitForm($(event.target), action, false, submitter);
	});

	$(document).on("click", 'button', function (event) {
		var target = $(event.target);

		if (target.prop("tagName") !== "BUTTON") {
			target = target.parents("button");
		}

		var alertsOnly = false;
		if (target.attr("data-async-form-alertsonly") !== undefined) {
			alertsOnly = true;
		}

		if (!target.attr("formaction")) return;

		if (target.hasClass("btn-danger") || target.attr("data-open-confirm") || target.hasClass("delete-button")) {
      if (target.hasClass("ignore-prompt")) {
        return;
      }
			var title = target.attr("title");
			if (title !== undefined) {
				if (!confirm("Deleting " + title + ". Are you sure you want to do this?")) {
					event.preventDefault(true);
					event.stopImmediatePropagation();
					return;
				}
			} else{
				if (!confirm("Are you sure you want to do this?")) {
					event.preventDefault(true);
					event.stopImmediatePropagation();
					return;
				}
			}
		}

		// Find the parent form using the parents or the form attribute
		var parentForm = target.parents("form");
		if (parentForm.length == 0) {
			if (target.attr("form")) {
				parentForm = $("#" + target.attr("form"));
				if (parentForm.length == 0) {
					return;
				}
			} else {
				return
			}
		}

		if (parentForm.attr("data-async-form") === undefined) {
			return;
		}

		event.preventDefault();
		if (target.attr("data-template-test") !== undefined && hasUnsavedTestSettings(parentForm[0])) {
			if (confirm("You have unsaved changes, save them and send the test?")) {
				saveThenTest(parentForm, target.attr("formaction"), alertsOnly, target[0]);
			}
			return;
		}
		submitForm(parentForm, target.attr("formaction"), alertsOnly, target[0]);

	});
}

// Test only fields like which feed to test with are marked data-test-option and don't count as settings
function testSettingsSignature(form) {
	return $(form.elements).not("[data-test-option]").serialize();
}

function yagInitTestForms(selectorPrefix) {
	$(selectorPrefix + "[data-template-test]").each(function (i, button) {
		if (button.form) button.form._yagTestBaseline = testSettingsSignature(button.form);
	});
}

function hasUnsavedTestSettings(form) {
	return form._yagTestBaseline !== undefined && testSettingsSignature(form) !== form._yagTestBaseline;
}

function saveThenTest(form, testURL, alertsOnly, button) {
	var action = form.attr("action") || window.location.pathname;
	lastAlertsHadError = false;
	navigate(action, "POST", serializeForm(form), false, true, true, function (success) {
		if (!success || lastAlertsHadError) return;
		markFormClean(form[0]);
		form[0]._yagTestBaseline = testSettingsSignature(form[0]);
		submitForm(form, testURL, alertsOnly, button);
	});
}

function submitForm(form, url, alertsOnly, button) {
	var serialized = serializeForm(form);
	lastAlertsHadError = false;
	var saveFeedback = prepareSaveFeedback(form, button);

	// a template test sends the editor's content without saving it, so the form stays unsaved
	var isTest = button !== undefined && $(button).attr("data-template-test") !== undefined;
	if (isTest) {
		var entry = $(button).closest(".entry");
		if (entry.length > 0) {
			serialized += "&TestIndex=" + entry.parent().children(".entry").index(entry);
		}
	}

	if (!alertsOnly) {
		alertsOnly = form.attr("data-async-form-alertsonly") !== undefined;
	}

	// Keep the current tab selected.
	var currentTab = null
	var tabElements = $(".tabs");
	if (tabElements.length > 0) {
		var activeHref = $(".tabs a.active").attr("href")
		if (activeHref && activeHref.charAt(0) === "#") {
			currentTab = activeHref
		}
	}

	navigate(url, "POST", serialized, false, true, alertsOnly, function (success) {
		if (!isTest) {
			markFormClean($(form)[0])
			if (success && !lastAlertsHadError) {
				$(form)[0]._yagTestBaseline = testSettingsSignature($(form)[0]);
				$(form).trigger("async-form-saved");
			}
		}
		if (currentTab) {
			$(".tabs a[href='" + currentTab + "']").tab("show");
		}
		if (saveFeedback) saveFeedback(success);
	});

	$.magnificPopup.close();
}

// The page is usually re-rendered after a save, so the clicked button is found again through its
// form's action and hidden id fields, which identify a row on pages with one form per row.
function formSignature(form) {
	var ids = $(form).find("input[type=hidden], input.hidden").map(function () { return this.name + "=" + this.value; }).get();
	return ($(form).attr("action") || "") + "|" + ids.join("&");
}

function prepareSaveFeedback(form, button) {
	if (!button || $(button).hasClass("btn-danger")) return null;

	var signature = formSignature(form);
	var buttonIndex = $(form).find("button").index(button);
	lastAlertsHadError = false;

	return function (success) {
		// Alerts in a re-rendered page are shown from a ready handler, which jQuery runs asynchronously.
		setTimeout(function () {
			var target = button;
			if (!document.body.contains(target)) {
				var matches = $("#main-content form").filter(function () { return formSignature(this) === signature; });
				target = matches.length === 1 ? matches.find("button").get(buttonIndex) : null;
			}
			if (target) flashSaveResult(target, success && !lastAlertsHadError);
		}, 50);
	};
}

function flashSaveResult(button, ok) {
	var $button = $(button);
	if ($button.data("save-flash")) return;

	var iconOnly = $button.text().trim() === "";
	var original = $button.html();
	var icon = ok ? "fa-check" : "fa-times";
	var isTest = $button.attr("data-template-test") !== undefined;
	var label = ok ? (isTest ? " Sent" : " Saved") : (isTest ? " Not sent" : " Not saved");
	$button.data("save-flash", true).html('<i class="fas ' + icon + '"></i>' + (iconOnly ? "" : label));
	setTimeout(function () {
		$button.html(original).removeData("save-flash");
	}, 1500);
}

function serializeForm(form) {
	var serialized = form.serialize();

	form.find("[data-content-editable-form]").each(function (i, v) {
		var name = $(v).attr("data-content-editable-form")
		var value = encodeURIComponent($(v).text())
		serialized += "&" + name + "=" + value;
	})

	return serialized
}

function yagInitUnsavedForms(selectorPrefix) {
	let unsavedForms = $(selectorPrefix + "form")
	unsavedForms.each(function (i, rawElem) {
		if (rawElem.classList.contains("no-unsaved-popup")) return;
		trackForm(rawElem);
	});
}

function trackForm(form) {
	form._yagSavedVersion = serializeForm($(form));

	$(form).change(checkForUnsavedChanges);
	$(`[form="${form.id}"]`).change(checkForUnsavedChanges);

	var observer = new MutationObserver(function (mutationList, observer) {
		if (!document.body.contains(form)) {
			observer.disconnect();
			removeUnsavedForm(form);
			return;
		}

		if (isSavingUnsavedForms)
			checkForUnsavedChanges();
	});

	observer.observe(document.body, { childList: true, subtree: true });

	function checkForUnsavedChanges() {
		if (serializeForm($(form)) !== form._yagSavedVersion) {
			addUnsavedForm(form);
		} else {
			removeUnsavedForm(form);
		}
	}
}

let unsavedChangesStack = [];
let isSavingUnsavedForms = false;
let pendingNavigation = null;

function addUnsavedForm(form) {
	if (!unsavedChangesStack.includes(form)) {
		unsavedChangesStack.push(form);
	}
}

function removeUnsavedForm(form) {
	let index = unsavedChangesStack.indexOf(form);
	if (index !== -1) {
		unsavedChangesStack.splice(index, 1);
	}
	if (unsavedChangesStack.length === 0) {
		$("#unsaved-changes-popup").attr("hidden", true);
	}
}

function markFormClean(form) {
	if (!form) return;
	form._yagSavedVersion = serializeForm($(form));
	removeUnsavedForm(form);
}

window.addEventListener('beforeunload', function (e) {
	if (unsavedChangesStack.length > 0) {
		e.preventDefault();
		e.returnValue = '';
	}
});


function guardUnsavedNavigation(navFn) {
	if (unsavedChangesStack.length === 0) {
		navFn();
		return;
	}

	pendingNavigation = navFn;
	$("#unsaved-changes-message").text("You have unsaved changes, would you like to save them?");
	$("#unsaved-changes-save-button").attr("hidden", false);
	$("#unsaved-changes-leave-button").attr("hidden", false);
	$("#unsaved-changes-popup").attr("hidden", false);
}

function resolvePendingNavigation() {
	let nav = pendingNavigation;
	pendingNavigation = null;
	if (nav) nav();
}

function leaveWithoutSaving() {
	unsavedChangesStack = [];
	$("#unsaved-changes-popup").attr("hidden", true);
	resolvePendingNavigation();
}

function saveUnsavedChanges() {
	let forms = unsavedChangesStack.slice();
	$("#unsaved-changes-save-button").attr("hidden", true);
	$("#unsaved-changes-leave-button").attr("hidden", true);
	isSavingUnsavedForms = true;
	saveNext();

	function saveNext() {
		if (forms.length === 0) {
			isSavingUnsavedForms = false;
			$("#unsaved-changes-popup").attr("hidden", true);
			resolvePendingNavigation();
			return;
		}

		let form = forms.shift();
		let action = $(form).attr("action") || window.location.pathname;
		let serialized = serializeForm($(form));

		navigate(action, "POST", serialized, false, true, true, function (success) {
			if (!success) {
				isSavingUnsavedForms = false;
				pendingNavigation = null;
				return;
			}
			markFormClean(form);
			saveNext();
		});

		$.magnificPopup.close();
	}
}

function navigateToAnchor(name) {
	name = name.substring(1);

	var elem = $("a[name=\"" + name + "\"]");
	if (elem.length < 1) {
		return;
	}

	$('html, body').animate({
		scrollTop: elem.offset().top - 60
	}, 500);

	var offset = elem.offset().top;
	console.log(offset)

	window.location.hash = "#" + name
}

function createRequest(method, path, data, cb) {
	var oReq = new XMLHttpRequest();
	oReq.addEventListener("load", cb);
	oReq.addEventListener("error", function () {
		window.location.href = '/';
	});
	oReq.open(method, path);

	if (data) {
		oReq.setRequestHeader("content-type", "application/json");
		oReq.send(JSON.stringify(data));
	} else {
		oReq.send();
	}
}

function toggleTheme() {
	var elem = document.documentElement;
	if (elem.classList.contains("dark")) {
		elem.classList.remove("dark");
		elem.classList.add("sidebar-light")
		document.cookie = "light_theme=true; max-age=3153600000; path=/"
	} else {
		elem.classList.add("dark");
		elem.classList.remove("sidebar-light")
		document.cookie = "light_theme=false; max-age=3153600000; path=/"
	}
}

function loadWidget(destinationParentID, path) {
	createRequest("GET", path + "?partial=1", null, function () {
		$("#" + destinationParentID).html(this.responseText);
	})
}
