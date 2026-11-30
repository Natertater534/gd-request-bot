package main

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Default chat replies. {placeholders} are filled in when sent; anything left
// blank in settings disables that reply.
var defaultMessages = map[string]string{
	"added":          `{user} added "{level}" by {creator} ({id}) to the queue at #{pos}.`,
	"addedFirst":     `{user} "{level}" by {creator} ({id}) is up next!`,
	"usage":          `{user} usage: {prefix}req <level ID or name>`,
	"notFound":       `{user} I couldn't find a level matching "{query}".`,
	"gdDown":         `{user} I couldn't reach the GD servers, try again in a moment.`,
	"closed":         `{user} requests are closed right now.`,
	"full":           `{user} the queue is full ({max} levels).`,
	"userLimit":      `{user} you already have {count} level(s) in the queue (max {max}).`,
	"cooldown":       `{user} you can request again in {seconds}s.`,
	"notAllowed":     `{user} only {who} can request levels right now.`,
	"duplicate":      `{user} "{level}" is already in the queue at #{pos}.`,
	"isCurrent":      `{user} "{level}" is being played right now!`,
	"recentlyPlayed": `{user} "{level}" was already played recently.`,
	"blockedUser":    `{user} you can't request levels here.`,
	"blockedLevel":   `{user} "{level}" ({id}) can't be requested.`,
	"blockedCreator": `{user} levels by {creator} can't be requested.`,
	"filtered":       `{user} "{level}" can't be requested ({reason}).`,
	"list":           `Queue ({count}): {list}`,
	"listEmpty":      `The queue is empty. {howto}`,
	"current":        `Now playing: "{level}" by {creator} ({id}), requested by {requester}.`,
	"noCurrent":      `Nothing is being played right now.`,
	"next":           `Next up: "{level}" by {creator} ({id}), requested by {requester}.`,
	"queueDone":      `That was the last level in the queue!`,
	"pos":            `{user} "{level}" is #{pos} of {count} in the queue.`,
	"posMany":        `{user} your levels: {list}.`,
	"posNone":        `{user} you don't have a level in the queue.`,
	"removed":        `{user} removed "{level}" ({id}) from the queue.`,
	"opened":         `Requests are OPEN! {howto}`,
	"closedNow":      `Requests are now closed.`,
	"randomOn":       `Random order is on: the next level is picked at random.`,
	"randomOff":      `Random order is off.`,
	"cleared":        `The queue was cleared ({count} levels).`,
	"silentOn":       `Silent mode on: I'll stop replying in chat.`,
	"silentOff":      `Silent mode off.`,
	"swapped":        `Swapped #{a} and #{b}.`,
	"moved":          `Moved "{level}" to #{pos}.`,
	"banned":         `{target} can't request levels anymore.`,
	"unbanned":       `{target} can request levels again.`,
	"levelBanned":    `Level {id} is now blocked.`,
	"levelUnbanned":  `Level {id} is no longer blocked.`,
	"info":           `"{level}" by {creator} ({id}): {difficulty}{stars}, {length}, song: {song}. {downloads} downloads, {likes} likes.`,
	"help":           `Commands: {commands}`,
	"badArgs":        `{user} usage: {usage}`,
	"notInQueue":     `{user} that level isn't in the queue.`,
}

// legacyMessages are earlier default replies. A saved reply that still equals one
// of these was never customized, so it's upgraded to the current default.
var legacyMessages = map[string][]string{
	"listEmpty": {`The queue is empty. Request with {prefix}req <level ID>`},
	"opened":    {`Requests are OPEN! Use {prefix}req <level ID>`},
}

// messageInfo documents each reply for the settings page.
var messageInfo = map[string]string{
	"added":          "A level was added",
	"addedFirst":     "A level was added and it's next (queue was empty)",
	"usage":          "!req with nothing after it",
	"notFound":       "No level matched the ID or name",
	"gdDown":         "GD servers didn't answer",
	"closed":         "Requests are closed",
	"full":           "Queue is at the max size",
	"userLimit":      "User already has the max number of levels queued",
	"cooldown":       "User is on cooldown",
	"notAllowed":     "User's role can't request (sub-only etc.)",
	"duplicate":      "Level is already in the queue",
	"isCurrent":      "Level is being played right now",
	"recentlyPlayed": "Level was played recently",
	"blockedUser":    "User is banned from requesting",
	"blockedLevel":   "Level is blocked",
	"blockedCreator": "Creator is blocked",
	"filtered":       "Level doesn't pass your filters",
	"list":           "!list",
	"listEmpty":      "!list when the queue is empty",
	"current":        "!current",
	"noCurrent":      "!current with nothing playing",
	"next":           "Announced when moving to the next level",
	"queueDone":      "Announced when the queue runs out",
	"pos":            "!pos (one level)",
	"posMany":        "!pos (several levels)",
	"posNone":        "!pos with no levels",
	"removed":        "!remove",
	"opened":         "Requests opened",
	"closedNow":      "Requests closed",
	"randomOn":       "Random order turned on",
	"randomOff":      "Random order turned off",
	"cleared":        "Queue cleared",
	"silentOn":       "Silent mode on",
	"silentOff":      "Silent mode off",
	"swapped":        "!swap",
	"moved":          "!move / !top",
	"banned":         "!ban",
	"unbanned":       "!unban",
	"levelBanned":    "!banlevel",
	"levelUnbanned":  "!unbanlevel",
	"info":           "!info",
	"help":           "!help",
	"badArgs":        "A command was used wrong",
	"notInQueue":     "Level isn't in the queue",
}

var rePlaceholder = regexp.MustCompile(`\{([a-zA-Z]+)\}`)

func renderTemplate(tpl string, data map[string]string) string {
	out := rePlaceholder.ReplaceAllStringFunc(tpl, func(m string) string {
		k := m[1 : len(m)-1]
		if v, ok := data[k]; ok {
			return v
		}
		return m
	})
	out = strings.Join(strings.Fields(out), " ")
	return strings.TrimSpace(out)
}

// truncateRunes cuts a string to max runes, adding an ellipsis when cut.
func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	if max <= 1 {
		return string(r[:max])
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
