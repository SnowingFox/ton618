import { runCli } from './cli';
import { migrateLegacyHome } from './runtime';

// TON-187: on first start move a pre-rename ~/.ton618 to ~/.galaxia (symlink left behind).
migrateLegacyHome(process.env);

const exitCode = await runCli();
process.exitCode = exitCode;
