import type { ChatPageDTO } from "./chat";

export type Status = "connecting" | "connected" | "reconnecting" | "disconnected";

export interface Channel {
  id: string;
  canJoin: boolean;
  parentId: string;
  name: string;
  topic: string;
  position: number;
  maxUsers: number;
  minJoinLevel: number;
  bitrate: number;
  application: "voip" | "audio";
  description: string;
}

export interface Participant {
  id: string;
  userId: string;
  channelId: string;
  name: string;
  muted: boolean;
  deafened: boolean;
  speaking: boolean;
  away: boolean;
}

export interface Snapshot {
  type: "snapshot" | "state";
  status: Status;
  error?: string;
  serverName: string;
  serverVersion: string;
  defaultChannelId: string;
  // The viewer's own access level; sent to administrators only.
  joinLevel: number;
  revision: string;
  chatRevision: string;
  sessionId: string;
  userId: string;
  channelId: string;
  muted: boolean;
  deafened: boolean;
  canAdmin: boolean;
  isOwner: boolean;
  canKick: boolean;
  canBan: boolean;
  canDrag: boolean;
  channels: Channel[];
  participants: Participant[];
  screenStreams: ScreenStream[];
}

export interface ScreenStream {
  id: string;
  ownerId: string;
  channelId: string;
}

type ChatTarget = { channelId: string; userId?: never } | { userId: string; channelId?: never };

type ChatCommand =
  | { type: "chat.watermark" }
  | { type: "chat.history" | "chat.pins"; cursor: string; forward?: boolean }
  | { type: "chat.changes" | "chat.read" | "chat.delete"; cursor: string }
  | { type: "chat.react"; cursor: string; text: string; forward: boolean }
  | { type: "chat.pin"; cursor: string; forward: boolean }
  | { type: "chat.send"; text: string; clientId: string; attachmentIds?: string[] };

export type Command =
  | { type: "join"; channelId: string }
  | { type: "mute" | "deafen" | "away"; value: boolean }
  | { type: "wake"; participantId: string }
  | { type: "chat.dialogs"; cursor: string }
  | (ChatTarget & ChatCommand);

export interface ClientEvent {
  time: string;
  sequence: string;
  kind: string;
  message: string;
}
// MemberJoined: the client core saw someone else enter the local channel.
export interface MemberJoined { type: "member-joined"; sessionId: string; name: string; channelId: string }
export type ServerEvent = Snapshot | { type: "events"; events: ClientEvent[] } | MemberJoined |
  { type: "result"; id: string; ok: boolean; error?: string; page?: ChatPageDTO } |
  { type: "friends"; kind: string };
export type Send = (command: Command) => Promise<ChatPageDTO | undefined>;

export interface WebSession {
  expiresAt: string | null;
  iceServers: RTCIceServer[];
}

export type LoginMode = "nickname" | "invite";
export type LoginInput = { nickname: string; password?: string } | { account: string; accessCode: string };

// The gateway's Sonoryx link, in the shape of the desktop ConnectionStatsDTO.
export interface VoiceDirection { known: boolean; desired: number; allowed: number; actual: number; reason: number; limited: boolean; restored: number; late: number; plc: number }
export interface ConnectionStats {
  sessionId: string;
  status: Status;
  pingMs: number;
  pingVariationMs: number;
  pingAvailable: boolean;
  pingVariationAvailable: boolean;
  incomingLoss: number;
  incomingKnown: boolean;
  outgoingLoss: number;
  outgoingKnown: boolean;
  lossBurstsSingle: number;
  lossBurstsDouble: number;
  lossBurstsLong: number;
  voice: { incoming: VoiceDirection; outgoing: VoiceDirection };
}
