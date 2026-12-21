import type { FlowEvent } from '@ton618/core/protocol';

/** One line of `ton flows events`: what happened, after the actor's name. */
export const describeFlowEvent = (ev: FlowEvent): string => {
  const step = ev.stepKey ? `[${ev.stepKey}]` : '';
  switch (ev.kind) {
    case 'created':
      return `drew the flow "${ev.to ?? ''}"`;
    case 'renamed':
      return `renamed it to "${ev.to ?? ''}"`;
    case 'summary':
      return `noted: ${ev.to ?? ''}`;
    case 'state_changed':
      return `${ev.from ?? ''} → ${ev.to ?? ''}`;
    case 'step_added':
      return `added ${step} ${ev.to ?? ''}`;
    case 'step_removed':
      return `removed ${step} ${ev.from ?? ''}`;
    case 'step_renamed':
      return `renamed ${step} to "${ev.to ?? ''}"`;
    case 'step_status':
      return `${step} ${ev.from || 'auto'} → ${ev.to ?? ''}`;
    case 'step_note':
      return `${step} ${ev.to ?? ''}`;
    case 'step_linked':
      return ev.to ? `linked ${step} to ${ev.to}` : `unlinked ${ev.from ?? ''} from ${step}`;
    case 'step_deps':
      return `${step} after ${ev.to || '(nothing)'}`;
    case 'step_idle':
      if (ev.stepKey === '_close') {
        return ev.from === 'delivered' ? 'every step finished: asked the captain to close it' : 'every step finished: asking the captain to close it';
      }
      return ev.from === 'delivered'
        ? `${step} idle: nudged the captain`
        : ev.from === 'claimed'
          ? `${step} idle: nudging the captain`
          : `${step} idle: nudge sent or tried`;
    case 'step_unpinned':
      return `${step} ${ev.to ?? 'issue'} closed: dropped the manual ${ev.from ?? ''} status`;
    case 'auto_closed':
      return 'every step finished: closed the flow';
    default:
      return `${ev.kind} ${step}`;
  }
};
