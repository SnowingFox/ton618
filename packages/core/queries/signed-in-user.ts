import type { QueryClient } from "@tanstack/react-query";
import type { AuthMe } from "../protocol/auth";
import { queryKeys } from "./keys";

/** Who is signed in right now, or undefined while that is loading. */
export function signedInUserId(queryClient: QueryClient): string | undefined {
  return queryClient.getQueryData<AuthMe>(queryKeys.auth.me())?.userId;
}
