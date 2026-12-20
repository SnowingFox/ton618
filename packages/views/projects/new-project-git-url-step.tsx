import * as React from "react";
import { FolderGit2, Link2 } from "lucide-react";
import { detectGitHostFromUrl, shortRemote, validateGitUrl } from "./new-project-model";

export interface GitUrlStepProps {
  value: string;
  onChange: (v: string) => void;
  onNext: () => void;
  onBack: () => void;
  inputSlot: (props: React.ComponentProps<"input"> & { icon?: React.ReactNode }) => React.JSX.Element;
  footerSlot: (props: { hints: readonly { keys: string; label: string }[]; onBack: () => void }) => React.JSX.Element;
}

/** Git URL entry step of the New Project dialog with automatic host badge detection. */
export function GitUrlStep({
  value,
  onChange,
  onNext,
  onBack,
  inputSlot: InputSlot,
  footerSlot: FooterSlot,
}: GitUrlStepProps): React.JSX.Element {
  const valid = validateGitUrl(value);
  const detected = valid ? detectGitHostFromUrl(valid) : null;
  const hostBadge =
    detected?.kind === "github" ? "GitHub" : detected?.kind === "gitlab" ? "GitLab" : detected ? "Git" : null;
  const [tried, setTried] = React.useState(false);
  const next = () => {
    setTried(true);
    if (valid) onNext();
  };
  return (
    <>
      <InputSlot
        icon={<Link2 className="size-4 shrink-0 text-muted-foreground-2" />}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            next();
          }
        }}
        placeholder="https://gitlab.com/group/repo.git or git@host:owner/repo.git"
        aria-label="Git URL"
        className="font-mono text-label"
      />
      <div className="flex min-h-12 items-center gap-3 px-4 py-2 text-caption text-muted-foreground-2">
        {valid ? (
          <>
            <FolderGit2 className="size-4 shrink-0 text-muted-foreground-1" />
            <span className="min-w-0 flex-1 truncate text-foreground">{shortRemote(valid)}</span>
            {hostBadge && (
              <span
                data-slot="git-url-host-badge"
                className="shrink-0 rounded-full border-[0.5px] border-border-2 px-2 py-0.5 text-micro text-foreground"
              >
                {hostBadge}
              </span>
            )}
            <span className="shrink-0">Next: pick destination</span>
          </>
        ) : (
          <span>{tried && value.trim() ? "That doesn’t look like a git URL." : "Paste a GitHub, GitLab, or self-hosted Git URL."}</span>
        )}
      </div>
      <FooterSlot
        hints={[
          { keys: "↵", label: "Next" },
          { keys: "Esc", label: "Back" },
        ]}
        onBack={onBack}
      />
    </>
  );
}
