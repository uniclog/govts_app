import {useEffect, useRef, useState} from "react";
import type {ChatMessageDTO} from "@client/api";
import {Icon} from "../../components/Icon";
import {errorText} from "../../locales";
import {useLocale} from "@client/locale";
import {channelNotificationScope} from "./channelNotifications";
import {friendsContext} from "./chatStore";
import {isInvited, takeInvitation, useFriendsContext} from "./friends";

// A message that is a contact is an invitation.
export function InviteCard({message, own, context}: {message: ChatMessageDTO; own: boolean; context: string}) {
    const {m} = useLocale();
    const friends = useFriendsContext();
    const [error, setError] = useState("");
    const [busy, setBusy] = useState(false);
    const contact = message.text.trim().toLowerCase();
    const state = friends?.dialog(contact)?.state;
    const friend = state === "friend";
    const self = contact === friends?.view?.contact;
    // Only a direct message of the voice server can be answered with the own contact.
    const direct = context !== friendsContext && message.channelId === "0" && !own;
    const ready = !!friends?.store?.dialogsLoaded && !friend && state !== "blocked" && !self;
    const accept = async (automatic = false) => {
        if (!friends || busy) return;
        const isReply = direct && takeInvitation(channelNotificationScope(context), message.senderId, message.id);
        if (automatic && !isReply) return;
        setBusy(true); setError("");
        try { await friends.accept(contact, message.senderName, direct ? message.senderId : "", isReply); }
        catch (e) { setError(errorText(e, m)); }
        finally { setBusy(false); }
    };
    const answered = useRef(false);
    const answer = direct && ready && isInvited(channelNotificationScope(context), message.senderId, message.id);
    useEffect(() => {
        if (!answer || answered.current) return;
        answered.current = true;
        void accept(true);
    });
    return <div className="invite-card">
        <Icon name="userPlus"/>
        <span>{own && self ? m.friends.invited : friend ? m.friends.already : own ? m.friends.invite : m.friends.inviteFrom(message.senderName)}</span>
        {ready && !own && <button type="button" className="friend-button is-primary" disabled={busy} onClick={() => void accept()}>{m.friends.accept}</button>}
        {error && <small role="alert">{error}</small>}
    </div>;
}
