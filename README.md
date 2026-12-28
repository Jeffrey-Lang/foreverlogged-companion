# ForeverLogged Companion

A small desktop app for Windows and macOS that keeps the **ForeverLogged** World of Warcraft addon in step with the [ForeverLogged site](https://foreverlogged.com).

A WoW addon cannot reach the internet. The companion runs next to the game and does that part:

- **Site to game.** It fetches your guild's consumable list, teams and planned raids and writes them into the addon's folder (`Interface/AddOns/ForeverLogged/CompanionData.lua`). The game reads that file at login and at `/reload`.
- **Game to site.** It reads what the addon saved in its saved variables (which the game writes at `/reload` and logout) and sends it to the site: the raid signups you made in game (`ForeverLoggedOutbox`), the character report (`ForeverLoggedReport`: what the addon saw on your level-60 guild characters), the loot council's awards of a master looter (`ForeverLoggedLoot`, since 1.4.0) and, new in 1.7.0, what you do for the site in the window of addon 3.0 (`ForeverLoggedActions`, see Actions below).

It has a dashboard that shows whether it is in sync, a settings tab, and an icon in the system tray: closing the window keeps it syncing in the background. It starts with your computer, in the background, and keeps itself up to date; both can be turned off in its Settings.

## Download

Get the latest version from the [releases page](https://github.com/Jeffrey-Lang/foreverlogged-companion/releases/latest), or from the [addon page of the site](https://foreverlogged.com/addon), which also has the step-by-step guide.

- **Windows 10 or newer:** run `ForeverLogged-Companion-Setup.exe`. It installs for your user only, without an administrator prompt, adds a Start menu entry and installs Microsoft Edge WebView2 if your system lacks it. Remove it again under "Installed apps" in Windows.
- **macOS 12 or newer** (Intel and Apple silicon): unpack `ForeverLogged-Companion-mac.zip` and move `ForeverLogged` to your Applications folder.

## How it works

1. **Linking.** The companion asks the site for a code and opens the site in your browser. You sign in there and approve the code. The companion then receives a token and stores it in your user settings folder (`companion.json`, readable by your user only). You can unlink it in the app or on your account page on the site.
2. **Syncing.** Every second it looks whether the game wrote the addon's saved variables, and within a few seconds after a `/reload` or logout it sends what is new: signups, the character report when it changed, loot awards (since 1.4.0) and actions (new in 1.7.0). What the site could not take goes again every 30 seconds. When the saved variables of one game account cannot be read (the file, or the folder it is in), the companion sends nothing for a moment; when it lasts, it goes on with the other accounts, forgets nothing of that one, and says in its window which account's folder it is. While the game runs, and for a quarter of an hour after the game wrote something or you used the companion, it asks the site every 5 seconds whether anything changed for your account (`GET /api/companion/stamp`, new in 1.7.0); otherwise once a minute. It fetches your data only when something did change, and every 5 minutes regardless. A site that cannot answer that question (yet) is asked for all your data every 30 seconds, as before 1.7.0. It rewrites the addon's data file only when something changed, and to note when it last checked with the site (`ForeverLoggedChecked`, new in 1.7.0; the addon shows you that time): at most once a minute while the game runs or you were around in the last quarter of an hour, and once every ten minutes otherwise.
3. **Reading.** The addon picks the guild of the character you are logged in with and shows your teams and the calendar.
4. **Loot awards** (new in 1.4.0). Each award goes to the site once per version (`POST /api/companion/loot`). The site answers per award: taken, refused with a reason (for example when the master looter is not your character on the site), or try again later. The companion remembers refused awards in its settings file and sends an unchanged one again only a day later (some refusals are yours to fix, such as claiming the master looter on the site), and then once a day while the site refuses it; it writes the reason into the addon's data file, and the addon shows the award as "Not accepted by the site" on its Loot tab. Once the site has an award, the addon drops it from its saved variables and the companion forgets it. An award the site took that is still in the saved variables a week later goes once more, so the site confirms it again with the next sync.

5. **Real pulls** (new in 1.5.0). When the raid leader marks a real pull in game (the addon's Real pull button or `/fl realpull`), the addon posts a line in raid chat and saves the mark. Every 5 seconds the companion reads what was added to the game's chat log (`Logs/WoWChatLog.txt`; the addon turns chat logging on) and sends a real pull of one of your own characters to the site at once (`POST /api/companion/marks`). The saved mark goes after `/reload` or logout too; the site takes both as the same one. On the site that boss counts its consumables from that try.
6. **BIS places** (new in 1.6.0). When the site admin sets a BIS place in game, the addon saves it. When the saved variables change, the companion sends the new ones to the site (`POST /api/companion/bis`), once per session. Only the site admin's account may set them; for any other account the site refuses and the companion says so once in its log and stops sending them.
7. **Actions** (new in 1.7.0). In the window of addon 3.0 you can answer a raid with a spec and a note, plan, change or cancel a raid if you are a raid leader, and change a few account settings: your display name, main and spec, the raid nights you cannot make, the raid bot's reminders, and the request to become a raid leader. The addon saves each of these as an action and the companion sends them to the site (`POST /api/companion/actions`, at most 50 per round). The site answers per action: done, or refused with a reason. The companion writes the answers into the addon's data file, where the addon drops what was answered and shows the reason of a refusal. A site that does not take actions yet leaves them waiting, and the companion says so once in its log. An action the companion cannot read (an addon newer than it may save one) is answered by the companion itself: refused, with the advice to update. An action the site gives no outcome for while it does answer the request goes again every round; the companion says once in its log that it waits, and when that has lasted an hour it answers the action itself, refused, so that it does not go for ever. When the site finds a request too big, the companion sends half of it; when that does not help either, the actions wait and the companion says so once in its log. The data file also names the companion's version (`ForeverLoggedCompanion`), so the addon knows its actions are read; with an older companion it keeps using the signups of `ForeverLoggedOutbox`.

The companion can read what your account can see of your guilds, sign your own characters up for raids, mark real pulls for them, carry out the actions above with the rights your account has on the site and, for the site admin, set BIS places. Nothing else.

## Privacy

The companion talks to the ForeverLogged site it is linked to (`https://foreverlogged.com` unless you point it elsewhere). Until 28 December 2026 the site lived at `https://forever-logged.jefdev.nl`; that address still answers, and from 1.7.1 a companion that used it moves to the new one by itself, with its link to your account as it was. It sends:

- the name of your computer, once, when you link it, so you can recognise it on your account page;
- its access token with every request;
- the raid signups you made in game (character name, raid, status);
- the character report: what the addon saw on your level-60 guild characters (name, class, level and guild; the tracked consumables and items in your bags, bank and keyring and what you wear; tracked reputations and completed tracked quests; your raid lockouts);
- new in 1.4.0, if you were the master looter of a loot council session: the awards you made (item, winner, answer or reason, time, instance and boss, the votes and who cast them unless your guild votes anonymously, the notes, and the other candidates' answers).
- new in 1.5.0: the real pulls you mark in game (your character, the time, and whether you cancelled it), only for your characters in guilds where you are an owner or officer on the site.
- new in 1.6.0, if you are the site admin: the BIS places you set in game (item id, name and quality, spec, place and time).
- new in 1.7.0: the actions you take in the addon's window: your answer to a raid (character, raid, status, spec and note), a raid you plan, change or cancel (guild, team, title, time, instance and note), and the account settings you change there (display name, main, spec, the nights you cannot raid, the raid bot's reminders on or off, the request to become a raid leader).

The full privacy policy of the site, the addon and this app is at <https://foreverlogged.com/privacy>.

It reads the addon's own saved variables file and, for real pulls, the game's chat log (`Logs/WoWChatLog.txt`, only while chat logging is on). From the chat log it uses only the addon's real pull lines of your own characters; nothing else from it leaves your computer. To tell whether you are playing, it also looks at when that file last changed, without opening it, and, new in 1.7.0, at whether the game runs: every 30 seconds it reads the names of the running programs. On Windows it reads only the name of each program (such as `Wow.exe`) from the system's process list, without opening or touching any program, and compares those names with the names of the program files in your game folder. On macOS it reads from `ps` where the program file of each running program of your own user lies, and checks whether one lies inside your game folder. It reads nothing else of other programs (no window titles, no command lines, nothing they do), uses that list only for this comparison, and never stores or sends it. It writes only the addon's own data file. **Updates.** To keep itself up to date it asks GitHub (`api.github.com`) a few times a day whether there is a newer release of this repository, and downloads it from GitHub when there is. Nothing about you is sent with that request beyond what any download reveals (your IP address and the program's version). It checks the download against the checksum published with the release before installing it. Turn this off under Settings, "Install updates automatically".

It has no analytics or telemetry. Apart from the update check described above, this program will not transfer any information to other networked systems unless specifically requested by the user or the person installing or operating it.

## Build it yourself

You need [Go](https://go.dev), [Node.js](https://nodejs.org) and the Wails 3 command line:

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
wails3 task windows:package INSTALL_SCOPE=user  # bin/ForeverLogged-Companion-Setup.exe (needs NSIS: makensis)
wails3 task darwin:package:universal # bin/ForeverLogged.app (on a Mac)
```

The code:

- `core/` does the work: linking, reading the addon's outbox, talking to the site, writing the data file. `core/loot.go` is the loot council's outbox, `core/actions.go` the actions, `core/watch.go` the look at the saved variables, `core/game.go` the look at whether the game runs and `core/stamp.go` the site's stamp.
- `main.go` and `service.go` are the app: window, tray icon, what the window can ask for. `updater.go` and `core/update.go` are the self-update, `autostart_*.go` is starting with the computer.
- `build/windows/nsis/project.nsi` is the Windows installer.
- `frontend/` is the window, in plain TypeScript.
- `cmd/console` is the same syncing as lines of text, for testing: `go run ./cmd/console -server http://localhost:3000 -wow <folder> -once`.

Set `FOREVERLOGGED_SERVER` to run the app against another site, `FOREVERLOGGED_CONFIG` to keep its settings in another file, and `FOREVERLOGGED_NO_UPDATE=1` to skip the update check.

Releases are built by GitHub Actions from this repository (`.github/workflows/release.yml`) when a version tag is pushed.

## Code signing policy

Free code signing provided by [SignPath.io](https://about.signpath.io), certificate by [SignPath Foundation](https://signpath.org).

**Status:** the application to SignPath Foundation is pending. Until it is approved, the Windows releases are not signed and Windows shows a warning the first time you run them. The macOS build is not signed with an Apple Developer ID.

- **Committers and reviewers:** [Jeffrey-Lang](https://github.com/Jeffrey-Lang)
- **Approvers:** [Jeffrey-Lang](https://github.com/Jeffrey-Lang)

Only binaries built by GitHub Actions from the source in this repository are submitted for signing. See [Privacy](#privacy) for what the program sends over the network.

## License

[MIT](LICENSE). The window and tray are built with [Wails](https://wails.io) (MIT).
