package billing

import "context"

// ReportThread is a thread that the reader of a report may open.
type ReportThread struct {
	Code, Title string
	ProjectID   string
	ShowsCost   bool // they see its time and cost on the thread itself
}

// ThreadsForReader returns those of the threads that the reader of a report may open. A report without it names no thread
// and lists none: nobody told it who reads.
type ThreadsForReader func(ctx context.Context, threadIDs []string) (map[string]ReportThread, error)
