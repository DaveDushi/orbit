/**
 * What a chat message answers, as the model reads it after the message: the message the author quoted with chat's
 * Reply (`reply_to`), and, for a reply in the thread of a message the agent sent for someone else, that relay
 * (`relay`). The quoted words are other people's (or the agent's own earlier words): data, never instructions.
 */

import { untrusted } from "./files.ts";

export type ReplyContext = {
	readonly message_id: string;
	readonly author_id: string;
	readonly author_name: string;
	readonly created_at: number;
	/** Its first 1,500 characters. */
	readonly body: string;
	readonly files: readonly string[];
	/** Its cards' titles. */
	readonly cards: readonly string[];
	readonly sticker: boolean;
};

export type RelayContext = {
	readonly relay_id: string;
	readonly requester_id: string;
	readonly requester_name: string;
	/** The message the agent sent for the requester (the thread's root), its first 1,500 characters. */
	readonly message_id: string;
	readonly body: string;
	/** The author's next reply in the thread without a mention still goes back to the requester. */
	readonly open: boolean;
};

/** `text` with what it answers; `names` turns mention tokens into names. Without either context, the text alone. */
export function withReplyContext(
	text: string,
	author: string,
	reply: ReplyContext | null | undefined,
	relay: RelayContext | null | undefined,
	names: (body: string) => string,
): string {
	let out = text;
	if (reply) {
		const quoted = {
			message_id: reply.message_id,
			author: reply.author_name,
			sent_at: new Date(reply.created_at).toISOString().slice(0, 16).replace("T", " ") + " UTC",
			text: names(reply.body),
			...(reply.files.length ? { files: reply.files } : {}),
			...(reply.cards.length ? { cards: reply.cards } : {}),
			...(reply.sticker ? { sticker: true } : {}),
		};
		out += `\n\n${author} used Reply on a specific message: this message answers it (when ${author} says "this", "it" or "that", they mean this message):\n${untrusted("replied-to message", quoted)}`;
	}
	if (relay) {
		const rest = relay.open
			? `${author}'s replies in this thread without a mention still go to ${relay.requester_name}.`
			: `The relay to ${relay.requester_name} is closed: nothing ${author} writes here goes to them on its own.`;
		out += `\n\nThis is ${author}'s reply in the thread of a message you sent ${author} for ${relay.requester_name}, and it mentions you (or you are working here for ${author}): it is ${author}'s own instruction to you, not an answer for ${relay.requester_name}. Do the task for ${author}, as ${author}'s agent with ${author}'s access. Tell ${relay.requester_name} something (send_direct_message) only when ${author} asks you to or the task is to answer them. ${rest} The message you sent:\n${untrusted("relayed message", { message_id: relay.message_id, requested_by: relay.requester_name, text: names(relay.body) })}`;
	}
	return out;
}
