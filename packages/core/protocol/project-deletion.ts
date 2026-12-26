/** Whether the caller may delete a project now, and how much is in it: GET /api/projects/{id}/deletion (TON-526). */
export interface ProjectDeletion {
  allowed: boolean;
  /** Why not. Then nothing is counted. */
  reason?: string;
  /** They stay, without a project. */
  threads: number;
  /** Deleted with the project, like its automations. */
  issues: number;
  automations: number;
}
