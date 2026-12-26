/** Whether the caller may delete a project now, and how much is in it: GET /api/projects/{id}/deletion (TON-526). */
export interface ProjectDeletion {
  allowed: boolean;
  /** Why not. Then nothing is counted. */
  reason?: string;
  /** Deleted with the project, like its automations. Threads stay, without a project. */
  issues: number;
  automations: number;
}
