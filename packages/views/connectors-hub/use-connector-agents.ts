import {
  useConnectorAgents,
  useCreateCaptain,
  useUpdateCaptain,
  type CaptainCard,
  type CreateCaptainInput,
  type UpdateCaptainInput,
} from "@ton618/core";

export type CreateConnectorAgentInput = CreateCaptainInput;
export type UpdateConnectorAgentInput = UpdateCaptainInput;

/** Managed connector agents (`captainKind === "connector"`), backed by `GET /api/bots?kind=connector`. */
export function useManagedConnectorAgents(): {
  data: CaptainCard[];
  isLoading: boolean;
  isError: boolean;
  refetch: () => Promise<unknown>;
} {
  const query = useConnectorAgents();
  return {
    data: query.data ?? [],
    isLoading: query.isLoading,
    isError: query.isError,
    refetch: query.refetch,
  };
}

export function useCreateConnectorAgent() {
  return useCreateCaptain();
}

export function useUpdateConnectorAgent() {
  return useUpdateCaptain();
}
