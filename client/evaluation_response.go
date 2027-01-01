package client

import (
	"encoding/json"
	"strconv"
)

// Evaluation endpoints wrap the server task and metrics in EvaluationDetail.
// Keep the SDK's existing flat return values while reading that wire shape.
type evaluationDetail struct {
	Task *struct {
		ID        string `json:"id"`
		DatasetID string `json:"dataset_id"`
		Status    int    `json:"status"`
		StartTime string `json:"start_time"`
		ErrorMsg  string `json:"err_msg"`
		Total     int    `json:"total"`
		Finished  int    `json:"finished"`
	} `json:"task"`
	Metric map[string]map[string]float64 `json:"metric"`
}

func readEvaluationDetail(body []byte) (bool, evaluationDetail, error) {
	var response struct {
		Success bool             `json:"success"`
		Data    evaluationDetail `json:"data"`
	}
	err := json.Unmarshal(body, &response)
	return response.Success, response.Data, err
}

func (d evaluationDetail) task() EvaluationTask {
	states := []string{"pending", "running", "completed", "failed"}
	status := strconv.Itoa(d.Task.Status)
	if d.Task.Status >= 0 && d.Task.Status < len(states) {
		status = states[d.Task.Status]
	}
	progress := 0
	if d.Task.Total > 0 {
		progress = min(100, d.Task.Finished*100/d.Task.Total)
	}
	return EvaluationTask{
		ID: d.Task.ID, DatasetID: d.Task.DatasetID, Status: status, Progress: progress,
		CreatedAt: d.Task.StartTime, ErrorMsg: d.Task.ErrorMsg,
	}
}

// UnmarshalJSON accepts the current nested server response and older flat responses.
func (r *EvaluationTaskResponse) UnmarshalJSON(body []byte) error {
	success, detail, err := readEvaluationDetail(body)
	if err != nil {
		return err
	}
	if detail.Task == nil {
		type flat EvaluationTaskResponse
		return json.Unmarshal(body, (*flat)(r))
	}
	r.Success = success
	r.Data = detail.task()
	return nil
}

// UnmarshalJSON retains task progress and both retrieval and generation metrics.
func (r *EvaluationResultResponse) UnmarshalJSON(body []byte) error {
	success, detail, err := readEvaluationDetail(body)
	if err != nil {
		return err
	}
	if detail.Task == nil {
		type flat EvaluationResultResponse
		return json.Unmarshal(body, (*flat)(r))
	}
	task := detail.task()
	metrics := make(map[string]float64)
	for _, group := range detail.Metric {
		for name, value := range group {
			metrics[name] = value
		}
	}
	r.Success = success
	r.Data = EvaluationResult{
		TaskID: task.ID, Status: task.Status, Progress: task.Progress, TotalQueries: detail.Task.Total,
		CreatedAt: task.CreatedAt, ErrorMsg: task.ErrorMsg, Metrics: metrics,
	}
	return nil
}
