// Types minimaux du module que fournit Claude Code. Les vrais viennent de lui,
// et `claude plugin validate` s'en sert.
declare module "claude-code" {
	export type Register = (on: (event: string, hook: (...args: any[]) => any) => void) => void;
}
