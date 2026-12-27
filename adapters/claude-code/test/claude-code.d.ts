// Types minimaux du module que fournit Claude Code. Les vrais viennent de lui,
// et `claude plugin validate` s'en sert.
declare module "claude-code" {
	type Hook = (...args: any[]) => any;
	type On = { (event: string, hook: Hook): void; (event: string, matcher: { tool: string }, hook: Hook): void };
	export type Register = (on: On) => void;
}
