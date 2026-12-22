// File de tâches asynchrones exécutées l'une après l'autre. L'échec d'une
// tâche est signalé et n'arrête pas les suivantes.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

export class Serial {
	private last: Promise<void> = Promise.resolve();
	private readonly failed: (err: unknown) => void;

	constructor(failed: (err: unknown) => void) {
		this.failed = failed;
	}

	/** Ajoute une tâche ; la promesse rendue ne rejette jamais. */
	run(task: () => Promise<void>): Promise<void> {
		this.last = this.last.then(task).catch((err) => {
			try {
				this.failed(err);
			} catch {
				// Le signalement ne doit pas bloquer la file.
			}
		});
		return this.last;
	}
}
