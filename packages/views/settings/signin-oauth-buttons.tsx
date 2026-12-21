import * as React from "react";
import { Building2 } from "lucide-react";
import { GitHubLogo, GoogleLogo, buttonVariants, cn } from "@ton618/ui";
import type { SignInLayout } from "./signin-model";

export interface SignInOAuthButtonsProps {
  layout: SignInLayout;
  githubLoginUrl: string;
  googleLoginUrl: string;
  ssoLoginUrl: string;
  inApp: boolean;
  onInAppSignIn?: () => void;
}

/**
 * OAuth / SSO sign-in buttons for /signin. When SSO is the sole sign-in option on the server,
 * it renders as the primary "plate" action; alongside GitHub, Google, email, or password,
 * every OAuth option shares the equal-weight "outline" treatment.
 */
export function SignInOAuthButtons({
  layout,
  githubLoginUrl,
  googleLoginUrl,
  ssoLoginUrl,
  inApp,
  onInAppSignIn,
}: SignInOAuthButtonsProps): React.JSX.Element {
  const handleInAppClick =
    inApp && onInAppSignIn
      ? (e: React.MouseEvent<HTMLAnchorElement>) => {
          e.preventDefault();
          onInAppSignIn();
        }
      : undefined;

  const ssoOnly =
    layout.sso &&
    !layout.github &&
    !layout.google &&
    !layout.email &&
    !layout.password;

  return (
    <div className="flex flex-col gap-2">
      {layout.github && (
        <a
          href={githubLoginUrl}
          onClick={handleInAppClick}
          className={cn(
            buttonVariants({
              variant: "outline",
              size: "lg",
              className: "w-full",
            }),
          )}
        >
          <GitHubLogo className="size-4 shrink-0" />
          <span>Continue with GitHub</span>
        </a>
      )}
      {layout.google && (
        <a
          href={googleLoginUrl}
          onClick={handleInAppClick}
          className={cn(
            buttonVariants({
              variant: "outline",
              size: "lg",
              className: "w-full",
            }),
          )}
        >
          <GoogleLogo className="size-4 shrink-0" />
          <span>Continue with Google</span>
        </a>
      )}
      {layout.sso && (
        <a
          href={ssoLoginUrl}
          onClick={handleInAppClick}
          className={cn(
            buttonVariants({
              variant: ssoOnly ? "plate" : "outline",
              size: "lg",
              className: "w-full",
            }),
          )}
        >
          <Building2 className="size-4 shrink-0" />
          <span className="truncate">Continue with {layout.ssoName || "SSO"}</span>
        </a>
      )}
    </div>
  );
}
