import {Events} from "@wailsio/runtime";
import {Companion} from "../bindings/foreverlogged/companion";

interface Guild { name: string; role: string; characters: string[]; teams: number; raids: number }
interface LogLine { at: string; kind: string; text: string }
interface State {
    version: string; server: string; status: string; message: string; linked: boolean; user: string;
    linkCode: string; linkUrl: string; wow: string; lastSync: string; guilds: Guild[]; log: LogLine[];
    every: number;
}

const $ = <T extends HTMLElement>(id: string) => document.getElementById(id) as T;
const clock = (iso: string) => new Date(iso).toLocaleTimeString([], {hour: "2-digit", minute: "2-digit"});

function el(tag: string, cls: string, text: string) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    e.textContent = text;
    return e;
}

function action(label: string, run: () => unknown, primary = false) {
    const b = el("button", primary ? "btn primary" : "btn", label) as HTMLButtonElement;
    b.addEventListener("click", () => void run());
    return b;
}

async function chooseFolder() {
    const answer = await Companion.ChooseFolder();
    $("settings-note").textContent = answer === "invalid"
        ? "That folder has no _forever_ folder with Interface in it. Choose your World of Warcraft folder."
        : "";
    if (answer === "invalid") selectTab("settings");
}

// What the banner says for each status: badge look, badge sign, title, subtitle, buttons.
function banner(s: State): [string, string, string, string, HTMLButtonElement[]] {
    switch (s.status) {
        case "ok":
            // In sync, except for something the companion says in its message: a game account it cannot read.
            if (s.message) return ["warn", "!", "Not everything is synced", s.message, [action("Sync now", () => Companion.SyncNow())]];
            return ["ok", "\u2713", "In sync", "Last synced " + (s.lastSync ? clock(s.lastSync) : "just now") + " · checks every " + (s.every || 30) + " seconds",
                [action("Sync now", () => Companion.SyncNow())]];
        case "unlinked":
            return ["warn", "!", "Not linked yet", s.message, [action("Link account", () => Companion.Link(), true)]];
        case "linking":
            return ["busy", "", s.linkCode ? "Approve the code on the site" : "Starting…", s.linkCode ? "Waiting for you to approve it." : s.message,
                s.linkCode ? [action("Open the site", () => Companion.OpenLink(), true), action("Cancel", () => Companion.CancelLink())] : []];
        case "nogame":
            return ["warn", "!", "Game folder not found", s.message, [action("Choose folder", chooseFolder, true)]];
        case "noaddon":
            return ["warn", "!", "Addon not installed", s.message, [action("Get the addon", () => Companion.OpenSite("/addon"), true)]];
        case "error":
            return ["bad", "!", "Not syncing", s.message, [action("Try again", () => Companion.SyncNow())]];
        default:
            return ["busy", "", "Starting…", s.message || "Checking with the site.", []];
    }
}

interface View { state: State; autostart: boolean; autoUpdate: boolean; update: string; updating: boolean; canUpdate: boolean }

function renderUpdate(v: View) {
    $("update").hidden = !v.update;
    if (v.update) {
        $("update-text").textContent = v.updating
            ? "Installing version " + v.update + "… The companion restarts by itself."
            : v.canUpdate
                ? "Version " + v.update + " is available."
                : "Version " + v.update + " is available. Move ForeverLogged to your Applications folder to update from here, or download it again.";
        $("update-actions").replaceChildren(...(v.updating ? [] : v.canUpdate
            ? [action("Install and restart", () => Companion.InstallUpdate(), true)]
            : [action("Download", () => Companion.OpenSite("/addon#companion"))]));
    }
    ($("autoupdate") as HTMLInputElement).checked = v.autoUpdate;
    $("update-line").textContent = v.canUpdate
        ? "New versions are downloaded from GitHub and installed in the background."
        : "This copy cannot replace itself where it is now. Move it to your Applications folder.";
}

function render(s: State, autostart: boolean) {
    const [look, sign, title, sub, buttons] = banner(s);
    $("badge").className = "badge " + look;
    $("badge").textContent = sign;
    $("banner-title").textContent = title;
    $("banner-sub").textContent = sub;
    $("banner-actions").replaceChildren(...buttons);

    $("code").hidden = !(s.status === "linking" && s.linkCode);
    $("code-value").textContent = s.linkCode;

    const account = $("account");
    const dot = el("span", "dot " + (s.status === "ok" && !s.message ? "ok" : s.status === "error" ? "bad" : "warn"), "");
    account.replaceChildren(dot, el("span", "", s.linked ? (s.user || "Linked") : "Not linked"));

    $("guilds").hidden = s.guilds.length === 0;
    $("guild-rows").replaceChildren(...s.guilds.map((g) => {
        const row = el("div", "row", "");
        const chars = g.characters.length > 0 ? g.characters.join(", ") : "None claimed yet";
        row.append(el("span", "", g.name), el("span", g.characters.length > 0 ? "" : "muted", chars), el("span", "cap muted", g.role));
        return row;
    }));

    const log = $("log");
    if (s.log.length === 0) {
        log.replaceChildren(el("li", "empty", "Nothing has happened yet."));
    } else {
        log.replaceChildren(...s.log.map((line) => {
            const li = el("li", "", "");
            const time = el("time", "", clock(line.at));
            li.append(time, el("span", line.kind === "info" ? "" : line.kind, line.text));
            return li;
        }));
    }

    $("wow-path").textContent = s.wow || "Not found yet";
    ($("autostart") as HTMLInputElement).checked = autostart;
    $("account-line").textContent = s.linked ? "Linked" + (s.user ? " as " + s.user : "") + "." : "This computer is not linked.";
    ($("unlink") as HTMLButtonElement).disabled = !s.linked;
    $("version").textContent = "ForeverLogged companion " + s.version;
}

async function refresh() {
    const view = (await Companion.View()) as unknown as View;
    render(view.state, view.autostart);
    renderUpdate(view);
}

function selectTab(name: string) {
    for (const tab of document.querySelectorAll<HTMLButtonElement>(".tab")) {
        const on = tab.dataset.tab === name;
        tab.classList.toggle("is-on", on);
        tab.setAttribute("aria-selected", String(on));
        $(tab.dataset.tab!).hidden = !on;
    }
}

for (const tab of document.querySelectorAll<HTMLButtonElement>(".tab")) {
    tab.addEventListener("click", () => selectTab(tab.dataset.tab!));
}
$("choose").addEventListener("click", () => void chooseFolder());
$("unlink").addEventListener("click", () => void Companion.Unlink());
$("quit").addEventListener("click", () => void Companion.Quit());
$("help").addEventListener("click", (e) => { e.preventDefault(); void Companion.OpenSite("/addon#companion"); });
$("autoupdate").addEventListener("change", async (e) => {
    await Companion.SetAutoUpdate((e.target as HTMLInputElement).checked);
    void refresh();
});
$("autostart").addEventListener("change", async (e) => {
    $("settings-note").textContent = await Companion.SetAutostart((e.target as HTMLInputElement).checked);
    void refresh();
});

// A click anywhere tells the companion that somebody is looking: it then checks with the site more often for a while.
document.addEventListener("click", () => void Companion.Touch());

Events.On("state", () => void refresh());
// "Last synced" and a missed event both stay honest with a slow tick.
setInterval(() => void refresh(), 15000);
void refresh();
