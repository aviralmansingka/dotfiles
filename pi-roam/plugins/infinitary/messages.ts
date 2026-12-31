// The plugin's texts people read: its kind's and view's titles, its ticks' labels and its card's strings.

import { infinitaryPlugin } from "./plugin.ts";

export const messages = infinitaryPlugin.messages({
	en: {
		kindTitle: "Task",
		kindDescription: "A unit of work with a key, a crewmate and its own working copy.",
		view: "Task",
		tickRead: "Read",
		tickWrite: "Work",
		cardRequestTitle: "Card",
		cardWaiting: "Waiting on the captain",
		openDecision: "This task already has an open decision.",
		notQueued: "Dispatch only tasks in the backlog or queue.",
		invalidDecision: "Give a decision 2 or 3 distinct choices and exactly one default.",
		invalidAction: "Choose one of the actions on the card.",
		invalidProject: "A project key is 2 to 6 uppercase letters or digits, such as WEB.",
		invalidStatus: "A task's status is backlog, queued, working, waiting, idle, done or dropped.",
		invalidPriority: "A task's priority is urgent, high, normal or low.",
		invalidRigor: "A task's rigor is quick, standard or careful.",
	},
	de: {
		kindTitle: "Aufgabe",
		kindDescription: "Eine Arbeitseinheit mit Schlüssel, Crewmitglied und eigenem Arbeitsverzeichnis.",
		view: "Aufgabe",
		tickRead: "Lesen",
		tickWrite: "Arbeiten",
		cardRequestTitle: "Karte",
		cardWaiting: "Wartet auf den Kapitän",
		openDecision: "Diese Aufgabe hat bereits eine offene Entscheidung.",
		notQueued: "Nur Aufgaben im Vorrat oder in der Warteschlange können zugewiesen werden.",
		invalidDecision: "Eine Entscheidung braucht 2 oder 3 verschiedene Optionen und genau eine Vorauswahl.",
		invalidAction: "Wähle eine Aktion auf der Karte.",
		invalidProject: "Ein Projektschlüssel hat 2 bis 6 Großbuchstaben oder Ziffern, etwa WEB.",
		invalidStatus: "Der Status einer Aufgabe ist backlog, queued, working, waiting, idle, done oder dropped.",
		invalidPriority: "Die Priorität einer Aufgabe ist urgent, high, normal oder low.",
		invalidRigor: "Die Gründlichkeit einer Aufgabe ist quick, standard oder careful.",
	},
});
