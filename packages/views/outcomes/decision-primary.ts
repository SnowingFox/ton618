/**
 * The ONE primary action of a decision card or row (TON-181, owner: black, pill): Approve /
 * "Approve $40 + $5/mo" on the budget card and row, Track goal, Complete, "Add $20". Everything
 * else on those cards stays ghost (⋯, Cancel, Dismiss, Keep monitoring).
 */
export const decisionPrimary = { variant: "primary", shape: "pill" } as const;
