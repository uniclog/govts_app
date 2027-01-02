export type ModuleField = {
 key: string;
 label: string;
 default?: string;
 required?: boolean;
} & (
 | {kind: "text" | "secret" | "textarea" | "checkbox"}
 | {kind: "select"; options: {value: string; label: string}[]}
 | {kind: "number"; min?: number; max?: number; step?: number}
);
export type ModuleSettings = {enabled: boolean; values: Record<string, string>; cooldownSeconds: number};
export type ModuleRequest = {action: "install" | "update" | "save" | "test" | "remove"; id?: string; url?: string; package?: string; settings?: ModuleSettings};
export type InstalledModule = {
 manifest: {id: string; name: string; version: string; runtime: string; events: string[]; network: string[]; fields: ModuleField[]; errors?: Record<string, string>};
 enabled: boolean; values: Record<string, string>; secrets: Record<string, boolean>; cooldownSeconds: number;
 pending: number; lastError: string; lastSentMs: number;
};
export type ModulesView = {modules: InstalledModule[]; error: string};
