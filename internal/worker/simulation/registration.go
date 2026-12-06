package simulation

import (
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// SimPoolWorkflowName and the activity names below are serialized into
// Temporal history. Keep their values stable even if the Go symbols move or
// are renamed.
const SimPoolWorkflowName = "SimPoolWorkflow"

const (
	activityNameLoadPoolState            = "LoadPoolState"
	activityNameLoadDraftCandidates      = "LoadDraftCandidates"
	activityNameDraftPick                = "DraftPick"
	activityNameProcessWaivers           = "ProcessWaivers"
	activityNameBuildFreeAgentPool       = "BuildFreeAgentPool"
	activityNameBuildManageRosterContext = "BuildManageRosterContext"
	activityNameManageRoster             = "ManageRoster"
	activityNameCollectDayStats          = "CollectDayStats"
	activityNameUpdateStandings          = "UpdateStandings"
	activityNameSetPoolStatus            = "SetPoolStatus"
	activityNameRecordDraftOrder         = "RecordDraftOrder"
	activityNamePickTeamName             = "PickTeamName"
	activityNameRecordDayDuration        = "RecordDayDuration"
	activityNameSetAutopilotLineups      = "SetAutopilotLineups"
)

// RegisterSimPoolWorkflow pins the workflow's serialized name rather than
// deriving it from the current Go function name.
func RegisterSimPoolWorkflow(w worker.Worker) {
	w.RegisterWorkflowWithOptions(SimPoolWorkflow, workflow.RegisterOptions{Name: SimPoolWorkflowName})
}

type activityRegistration struct {
	name string
	fn   any
}

// RegisterActivities pins every simulation activity's serialized name. The
// method list is intentionally explicit.
func RegisterActivities(w worker.Worker, acts *Activities) {
	for _, registration := range activityRegistrations(acts) {
		w.RegisterActivityWithOptions(registration.fn, activity.RegisterOptions{Name: registration.name})
	}
}

// RegisterSimQueueActivities registers, under the same pinned names, the
// turn activities a claude-code agent runs on shared.TaskQueueSim
// (turnActivityOptions): a --worker-queue=sim worker polls only those.
func RegisterSimQueueActivities(w worker.Worker, acts *Activities) {
	for _, registration := range simQueueActivityRegistrations(acts) {
		w.RegisterActivityWithOptions(registration.fn, activity.RegisterOptions{Name: registration.name})
	}
}

func simQueueActivityRegistrations(acts *Activities) []activityRegistration {
	return []activityRegistration{
		{activityNamePickTeamName, acts.PickTeamName},
		{activityNameDraftPick, acts.DraftPick},
		{activityNameManageRoster, acts.ManageRoster},
	}
}

func activityRegistrations(acts *Activities) []activityRegistration {
	return []activityRegistration{
		{activityNameLoadPoolState, acts.LoadPoolState},
		{activityNameLoadDraftCandidates, acts.LoadDraftCandidates},
		{activityNameDraftPick, acts.DraftPick},
		{activityNameProcessWaivers, acts.ProcessWaivers},
		{activityNameBuildFreeAgentPool, acts.BuildFreeAgentPool},
		{activityNameBuildManageRosterContext, acts.BuildManageRosterContext},
		{activityNameManageRoster, acts.ManageRoster},
		{activityNameCollectDayStats, acts.CollectDayStats},
		{activityNameUpdateStandings, acts.UpdateStandings},
		{activityNameSetPoolStatus, acts.SetPoolStatus},
		{activityNameRecordDraftOrder, acts.RecordDraftOrder},
		{activityNamePickTeamName, acts.PickTeamName},
		{activityNameRecordDayDuration, acts.RecordDayDuration},
		{activityNameSetAutopilotLineups, acts.SetAutopilotLineups},
	}
}

// RegisterExperimentBatchWorkflow pins the experiment batch workflow's
// serialized name.
func RegisterExperimentBatchWorkflow(w worker.Worker) {
	w.RegisterWorkflowWithOptions(SimExperimentBatchWorkflow, workflow.RegisterOptions{Name: SimExperimentBatchWorkflowName})
}

// RegisterExperimentActivities pins every experiment batch activity's
// serialized name.
func RegisterExperimentActivities(w worker.Worker, acts *ExperimentActivities) {
	for _, registration := range experimentActivityRegistrations(acts) {
		w.RegisterActivityWithOptions(registration.fn, activity.RegisterOptions{Name: registration.name})
	}
}

func experimentActivityRegistrations(acts *ExperimentActivities) []activityRegistration {
	return []activityRegistration{
		{activityNameLoadExperimentPlan, acts.LoadExperimentPlan},
		{activityNameStartExperimentAttempt, acts.StartExperimentAttempt},
		{activityNameFinishExperimentAttempt, acts.FinishExperimentAttempt},
		{activityNameFinishExperimentBatch, acts.FinishExperimentBatch},
	}
}
