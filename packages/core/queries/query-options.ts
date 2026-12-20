import type {
  QueryKey,
  UseQueryOptions,
} from "@tanstack/react-query";

export type QueryOptionOverrides<
  TData,
  TQueryKey extends QueryKey = QueryKey,
> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

export function combineEnabled<TData, TQueryKey extends QueryKey>(
  required: boolean,
  userEnabled: QueryOptionOverrides<TData, TQueryKey>["enabled"],
): QueryOptionOverrides<TData, TQueryKey>["enabled"] {
  if (!required) {
    return false;
  }
  if (typeof userEnabled === "function") {
    return (query) => required && userEnabled(query);
  }
  return userEnabled ?? true;
}
