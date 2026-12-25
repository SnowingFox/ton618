/**
 * What people read where a server keeps copies of the files of sleeping sandboxes (TON-362): on the site's /privacy page and in
 * the app under Settings > Usage > Sandboxes, because a server of one's own has no such page. Nobody reads it elsewhere.
 */
export const COPIES_NOTICE = {
  en: "While a sandbox sleeps, the ton618 server keeps a copy of the files in its /workspace folder, so that you can still download your work if the sandbox is lost. Files that look secret by their name, such as .env, are left out, and so is every file with exactly the same content. A secret that also stands in another file, for example together with other text, stays in the copy. Installed packages are left out too. The copy is not encrypted there. Only people who can open every thread that worked in the sandbox can download it, and no agent can. It is deleted 30 days after the sandbox ends, or when one of these threads or its project is deleted.",
  zh: "沙盒休眠时，ton618 的服务器会保留一份 /workspace 文件夹里文件的副本，这样即使沙盒丢失，你仍然可以下载自己的工作成果。名称看起来像机密的文件（例如 .env）不会复制，内容与它们完全相同的文件也不会复制。如果机密内容还写在别的文件里，例如和其他文字放在一起，它会留在副本中。已安装的软件包也不会复制。副本在服务器上没有加密。只有能打开在这个沙盒里工作过的每一个对话的人才能下载，AI 不能下载。沙盒结束 30 天后，或者其中一个对话或它的项目被删除时，副本会被删除。",
} as const;

let last = false;

/** Whether the server behind the site keeps such copies. An answer that doesn't come changes nothing: then the last one counts. */
export async function serverKeepsCopies(serverUrl: string | undefined): Promise<boolean> {
  if (!serverUrl) return false;
  try {
    const res = await fetch(`${serverUrl.replace(/\/+$/, "")}/api/health`, { cache: "no-store", signal: AbortSignal.timeout(2000) });
    const said = (await res.json()) as { cloudCopies?: unknown } | null;
    if (res.ok) last = said?.cloudCopies === true;
  } catch {
    // The page is there without the server too.
  }
  return last;
}
