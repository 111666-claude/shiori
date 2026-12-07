// Reading lists editor for the server-rendered management page.
// Plain ES module: talks to the /api/v1/reading-lists endpoints and handles
// optimistic-concurrency conflicts by reloading the latest server state.

const ROOT = (window.__SHIORI_ROOT__ || "/").endsWith("/")
	? window.__SHIORI_ROOT__ || "/"
	: (window.__SHIORI_ROOT__ || "/") + "/";
const API_BASE = ROOT + "api/v1";
const TOKEN_KEY = "shiori-token";

const state = {
	lists: [],
	current: null, // ReadingListDetail
	draftIds: [], // ordered bookmark ids being edited
	bookmarkCache: new Map(), // id -> bookmark DTO (detail items + picker results)
	pickerSelected: new Set(),
};

const $ = (id) => document.getElementById(id);

function token() {
	return localStorage.getItem(TOKEN_KEY) || "";
}

function setToken(t) {
	localStorage.setItem(TOKEN_KEY, t);
	const rootPath = new URL(ROOT, window.location.origin).pathname;
	// Mirror the legacy UI cookie so middleware-based auth works everywhere.
	document.cookie = `token=${t}; Path=${rootPath}; SameSite=Lax`;
}

function clearToken() {
	localStorage.removeItem(TOKEN_KEY);
	const rootPath = new URL(ROOT, window.location.origin).pathname;
	document.cookie = `token=; Path=${rootPath}; Expires=Thu, 01 Jan 1970 00:00:00 GMT;`;
}

function showMessage(el, kind, text, ttlMs = 6000) {
	el.className = `msg ${kind}`;
	el.textContent = text;
	if (ttlMs > 0) {
		clearTimeout(el._ttl);
		el._ttl = setTimeout(() => {
			el.className = "msg";
			el.textContent = "";
		}, ttlMs);
	}
}

async function api(path, options = {}) {
	const headers = {
		"Content-Type": "application/json",
		"X-Shiori-Response-Format": "new",
		...(token() ? { Authorization: `Bearer ${token()}` } : {}),
		...(options.headers || {}),
	};
	const res = await fetch(ROOT + path.replace(/^\//, ""), {
		...options,
		headers,
		credentials: "same-origin",
	});

	let body = null;
	const ct = res.headers.get("Content-Type") || "";
	if (ct.includes("application/json")) {
		body = await res.json();
	}
	if (!res.ok) {
		const err = new Error(body?.error || res.statusText || `Request failed (${res.status})`);
		err.status = res.status;
		err.body = body;
		throw err;
	}
	if (res.status === 204) return null;
	return body;
}

// ---------- Auth bootstrap ----------

async function bootstrap() {
	if (!token()) {
		showLogin();
		return;
	}
	try {
		await api("/api/v1/auth/me");
		showApp();
		await loadLists();
	} catch (err) {
		if (err.status === 401 || err.status === 403) {
			clearToken();
			showLogin();
		} else {
			// Network/server error: still show the app shell and let the user retry.
			showApp();
			showMessage($("lists-msg"), "error", `Could not reach the API: ${err.message}`);
		}
	}
}

function showLogin() {
	$("login-panel").classList.remove("hidden");
	$("app-panel").classList.add("hidden");
	setTimeout(() => $("login-password").focus(), 50);
}

function showApp() {
	$("login-panel").classList.add("hidden");
	$("app-panel").classList.remove("hidden");
}

async function handleLogin() {
	const username = $("login-username").value.trim();
	const password = $("login-password").value;
	const msg = $("login-msg");
	if (!username || !password) {
		showMessage(msg, "error", "Username and password are required.");
		return;
	}
	$("login-btn").disabled = true;
	try {
		const resp = await fetch(ROOT + "api/v1/auth/login", {
			method: "POST",
			headers: { "Content-Type": "application/json", "X-Shiori-Response-Format": "new" },
			body: JSON.stringify({ username, password, remember_me: true }),
		});
		const data = await resp.json().catch(() => null);
		if (!resp.ok) {
			throw new Error(data?.error || "Login failed");
		}
		setToken(data.token);
		$("login-password").value = "";
		showMessage(msg, "ok", "Signed in.");
		await bootstrap();
	} catch (err) {
		showMessage(msg, "error", err.message);
	} finally {
		$("login-btn").disabled = false;
	}
}

// ---------- Lists sidebar ----------

async function loadLists(selectId) {
	try {
		const data = await api("/api/v1/reading-lists");
		state.lists = data.lists || [];
		renderLists();
		if (selectId != null) {
			await selectList(selectId);
		}
	} catch (err) {
		showMessage($("lists-msg"), "error", `Failed to load lists: ${err.message}`);
	}
}

function renderLists() {
	const container = $("lists-container");
	container.innerHTML = "";
	if (state.lists.length === 0) {
		const p = document.createElement("p");
		p.className = "muted";
		p.textContent = "No reading lists yet — create the first one above.";
		container.appendChild(p);
		return;
	}
	for (const list of state.lists) {
		const btn = document.createElement("button");
		btn.type = "button";
		btn.className = "list-item" + (state.current?.id === list.id ? " active" : "");
		const t = document.createElement("span");
		t.className = "t";
		t.textContent = list.title;
		const s = document.createElement("span");
		s.className = "s";
		s.textContent = `/${list.slug} · ${list.publicItemCount}/${list.itemCount} public · v${list.version}`;
		btn.append(t, s);
		btn.addEventListener("click", () => selectList(list.id));
		container.appendChild(btn);
	}
}

async function createList() {
	const title = $("new-list-title").value.trim();
	if (!title) {
		showMessage($("lists-msg"), "error", "Please enter a title for the new list.");
		return;
	}
	$("new-list-btn").disabled = true;
	try {
		const detail = await api("/api/v1/reading-lists", {
			method: "POST",
			body: JSON.stringify({ title, description: "", slug: "", bookmark_ids: [] }),
		});
		$("new-list-title").value = "";
		await loadLists(detail.id);
		showMessage($("editor-msg"), "ok", `List "${detail.title}" created. Add bookmarks and arrange their order.`);
	} catch (err) {
		showMessage($("lists-msg"), "error", `Could not create list: ${err.message}`);
	} finally {
		$("new-list-btn").disabled = false;
	}
}

// ---------- Editor ----------

async function selectList(id) {
	try {
		const detail = await api(`/api/v1/reading-lists/${id}`);
		setCurrent(detail);
	} catch (err) {
		showMessage($("editor-msg"), "error", `Failed to open list: ${err.message}`);
	}
}

function setCurrent(detail) {
	state.current = detail;
	state.draftIds = detail.items.map((i) => i.bookmark.id);
	for (const item of detail.items) {
		state.bookmarkCache.set(item.bookmark.id, item.bookmark);
	}
	$("editor-empty").classList.add("hidden");
	$("editor").classList.remove("hidden");
	$("edit-title").value = detail.title;
	$("edit-description").value = detail.description || "";
	$("edit-slug").value = detail.slug;
	$("version-pill").textContent = `version ${detail.version}`;
	$("public-link").href = `${ROOT}lists/${encodeURIComponent(detail.slug)}`;
	$("public-link").textContent = `Public page: /lists/${detail.slug} ↗`;
	$("order-state").textContent = "";
	renderItems();
	renderLists();
}

function bookmarkById(id) {
	return state.bookmarkCache.get(id);
}

function renderItems() {
	const container = $("items-container");
	container.innerHTML = "";
	$("items-count").textContent = `(${state.draftIds.length})`;

	if (state.draftIds.length === 0) {
		const p = document.createElement("p");
		p.className = "muted";
		p.textContent = "No bookmarks in this list yet. Use “Add existing bookmarks”.";
		container.appendChild(p);
		return;
	}

	state.draftIds.forEach((id, index) => {
		const bm = bookmarkById(id);
		const row = document.createElement("div");
		row.className = "entry-row";

		const pos = document.createElement("span");
		pos.className = "entry-pos";
		pos.textContent = String(index + 1);

		const main = document.createElement("div");
		main.className = "entry-main";
		const title = document.createElement("div");
		title.className = "entry-title";
		title.textContent = bm ? bm.title : `Bookmark #${id} (unavailable)`;
		const sub = document.createElement("div");
		sub.className = "entry-sub";
		sub.textContent = bm ? bm.url : "";
		main.append(title, sub);
		if (bm) {
			const tag = document.createElement("span");
			tag.className = "pub-tag " + (bm.public === 1 ? "public" : "private");
			tag.textContent = bm.public === 1 ? "public" : "private";
			title.appendChild(tag);
		}

		const actions = document.createElement("div");
		actions.className = "entry-actions";
		const up = makeSmallButton("↑", "Move up", () => moveItem(index, -1), index === 0);
		const down = makeSmallButton("↓", "Move down", () => moveItem(index, 1), index === state.draftIds.length - 1);
		const remove = makeSmallButton("✕", "Remove from list", () => removeItem(index));
		remove.classList.add("danger");
		actions.append(up, down, remove);

		row.append(pos, main, actions);
		container.appendChild(row);
	});
}

function makeSmallButton(label, title, onClick, disabled = false) {
	const btn = document.createElement("button");
	btn.type = "button";
	btn.className = "small";
	btn.textContent = label;
	btn.title = title;
	btn.disabled = disabled;
	btn.addEventListener("click", onClick);
	return btn;
}

function markDirty() {
	$("order-state").textContent = "unsaved changes";
}

function moveItem(index, delta) {
	const target = index + delta;
	if (target < 0 || target >= state.draftIds.length) return;
	const [id] = state.draftIds.splice(index, 1);
	state.draftIds.splice(target, 0, id);
	renderItems();
	markDirty();
}

function removeItem(index) {
	state.draftIds.splice(index, 1);
	renderItems();
	markDirty();
}

async function saveOrder() {
	if (!state.current) return;
	const btn = $("save-order-btn");
	btn.disabled = true;
	try {
		const detail = await api(`/api/v1/reading-lists/${state.current.id}/items`, {
			method: "PUT",
			body: JSON.stringify({ version: state.current.version, bookmark_ids: state.draftIds }),
		});
		setCurrent(detail);
		showMessage($("editor-msg"), "ok", `Order saved — list is now version ${detail.version}.`);
		await loadLists();
	} catch (err) {
		if (err.status === 409) {
			const currentVersion = err.body?.currentVersion;
			showMessage(
				$("editor-msg"),
				"error",
				`This list was edited by someone else (current version ${currentVersion ?? "?"}). Reloading the latest order — please apply your changes again.`,
				10000,
			);
			await selectList(state.current.id);
			await loadLists();
		} else {
			showMessage($("editor-msg"), "error", `Could not save order: ${err.message}`);
		}
	} finally {
		btn.disabled = false;
	}
}

async function saveMeta() {
	if (!state.current) return;
	const payload = {
		version: state.current.version,
		title: $("edit-title").value.trim(),
		description: $("edit-description").value,
		slug: $("edit-slug").value.trim(),
	};
	if (!payload.title) {
		showMessage($("editor-msg"), "error", "Title must not be empty.");
		return;
	}
	$("save-meta-btn").disabled = true;
	try {
		const detail = await api(`/api/v1/reading-lists/${state.current.id}`, {
			method: "PATCH",
			body: JSON.stringify(payload),
		});
		setCurrent(detail);
		showMessage($("editor-msg"), "ok", `Details saved — list is now version ${detail.version}.`);
		await loadLists();
	} catch (err) {
		if (err.status === 409) {
			showMessage($("editor-msg"), "error", "The list details were changed by someone else. Reloading…", 10000);
			await selectList(state.current.id);
			await loadLists();
		} else {
			showMessage($("editor-msg"), "error", `Could not save details: ${err.message}`);
		}
	} finally {
		$("save-meta-btn").disabled = false;
	}
}

async function deleteList() {
	if (!state.current) return;
	const ok = window.confirm(`Delete reading list "${state.current.title}"? This cannot be undone.`);
	if (!ok) return;
	try {
		await api(`/api/v1/reading-lists/${state.current.id}`, { method: "DELETE" });
		state.current = null;
		state.draftIds = [];
		$("editor").classList.add("hidden");
		$("editor-empty").classList.remove("hidden");
		showMessage($("lists-msg"), "ok", "List deleted.");
		await loadLists();
	} catch (err) {
		showMessage($("editor-msg"), "error", `Could not delete list: ${err.message}`);
	}
}

// ---------- Bookmark picker ----------

function openPicker() {
	state.pickerSelected = new Set();
	$("picker-backdrop").classList.remove("hidden");
	$("picker-search").value = "";
	$("picker-results").innerHTML = '<div class="picker-row muted">Type a keyword and search.</div>';
	setTimeout(() => $("picker-search").focus(), 50);
}

function closePicker() {
	$("picker-backdrop").classList.add("hidden");
}

async function searchBookmarks() {
	const keyword = $("picker-search").value.trim();
	const results = $("picker-results");
	results.innerHTML = '<div class="picker-row"><span class="spinner"></span> Searching…</div>';
	try {
		// Legacy bookmark listing (authenticated) supports keyword search.
		const data = await api(`/api/bookmarks?keyword=${encodeURIComponent(keyword)}&page=1`);
		const bookmarks = data.bookmarks || [];
		results.innerHTML = "";
		if (bookmarks.length === 0) {
			results.innerHTML = '<div class="picker-row muted">No bookmarks match.</div>';
			return;
		}
		for (const bm of bookmarks) {
			state.bookmarkCache.set(bm.id, bm);
			const already = state.draftIds.includes(bm.id);
			const row = document.createElement("label");
			row.className = "picker-row" + (state.pickerSelected.has(bm.id) ? " selected" : "");
			const cb = document.createElement("input");
			cb.type = "checkbox";
			cb.checked = state.pickerSelected.has(bm.id) || already;
			cb.disabled = already;
			cb.addEventListener("change", () => {
				if (cb.checked) state.pickerSelected.add(bm.id);
				else state.pickerSelected.delete(bm.id);
				row.classList.toggle("selected", cb.checked);
			});
			const text = document.createElement("div");
			text.style.minWidth = "0";
			const t = document.createElement("div");
			t.style.fontWeight = "600";
			t.style.whiteSpace = "nowrap";
			t.style.overflow = "hidden";
			t.style.textOverflow = "ellipsis";
			t.textContent = bm.title;
			const s = document.createElement("div");
			s.className = "muted";
			s.style.fontSize = "12px";
			s.textContent = `${bm.url}${already ? " · already in list" : ""}`;
			text.append(t, s);
			row.append(cb, text);
			results.appendChild(row);
		}
	} catch (err) {
		results.innerHTML = "";
		const row = document.createElement("div");
		row.className = "picker-row";
		row.style.color = "var(--danger)";
		row.textContent = `Search failed: ${err.message}`;
		results.appendChild(row);
	}
}

function confirmPicker() {
	let added = 0;
	for (const id of state.pickerSelected) {
		if (!state.draftIds.includes(id)) {
			state.draftIds.push(id);
			added++;
		}
	}
	closePicker();
	if (added > 0) {
		renderItems();
		markDirty();
		showMessage($("editor-msg"), "ok", `Added ${added} bookmark(s). Save order to persist.`);
	}
}

// ---------- Wiring ----------

$("login-btn").addEventListener("click", handleLogin);
$("login-password").addEventListener("keydown", (e) => {
	if (e.key === "Enter") handleLogin();
});
$("logout-btn").addEventListener("click", () => {
	clearToken();
	location.reload();
});
$("new-list-btn").addEventListener("click", createList);
$("new-list-title").addEventListener("keydown", (e) => {
	if (e.key === "Enter") createList();
});
$("save-meta-btn").addEventListener("click", saveMeta);
$("save-order-btn").addEventListener("click", saveOrder);
$("delete-list-btn").addEventListener("click", deleteList);
$("reload-btn").addEventListener("click", () => state.current && selectList(state.current.id));
$("add-bookmarks-btn").addEventListener("click", openPicker);
$("picker-cancel-btn").addEventListener("click", closePicker);
$("picker-confirm-btn").addEventListener("click", confirmPicker);
$("picker-search-btn").addEventListener("click", searchBookmarks);
$("picker-search").addEventListener("keydown", (e) => {
	if (e.key === "Enter") searchBookmarks();
});
$("picker-backdrop").addEventListener("click", (e) => {
	if (e.target === $("picker-backdrop")) closePicker();
});

bootstrap();
