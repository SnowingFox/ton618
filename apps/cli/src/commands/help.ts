import type { CAC } from 'cac';
import { renderHelp, renderTree } from '../cli/help';
import type { GalaxiaCommandRuntime } from '../runtime';

/** Register explicit `galaxia help [command]` output. */
export const registerHelpCommand = (cli: CAC, runtime: GalaxiaCommandRuntime) => {
  cli
    .command('help [...command]', 'Show help for a command')
    .option('-t, --tree', 'Print the full command tree')
    .action((command: string[] | undefined, options: { tree?: boolean }) => {
      if (options.tree === true) {
        runtime.stdout(renderTree(cli));
        return 0;
      }
      const commandName =
        Array.isArray(command) && command.length > 0
          ? command.join(' ')
          : undefined;
      runtime.stdout(renderHelp(cli, commandName));
      return 0;
    });
};
