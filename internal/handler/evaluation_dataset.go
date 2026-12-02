package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type evaluationDatasetImport struct {
	DatasetID      string `json:"dataset_id"`
	QuestionsJSONL string `json:"questions_jsonl"`
	CorpusJSONL    string `json:"corpus_jsonl"`
}

func (e *EvaluationHandler) datasetLibrary(c *gin.Context) interfaces.EvaluationDatasetLibrary {
	library, ok := e.datasetService.(interfaces.EvaluationDatasetLibrary)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Evaluation dataset storage is unavailable"})
		return nil
	}
	return library
}

// ImportEvaluationDataset validates and persists one immutable dataset version.
// It performs no indexing, source-system access or model calls.
func (e *EvaluationHandler) ImportEvaluationDataset(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 24<<20)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var request evaluationDatasetImport
	if err := decoder.Decode(&request); err != nil || !evaldata.ValidName(request.DatasetID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid or oversized evaluation dataset import"})
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unexpected trailing import data"})
		return
	}
	bundle, err := evaldata.Parse(strings.NewReader(request.QuestionsJSONL), strings.NewReader(request.CorpusJSONL))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	library := e.datasetLibrary(c)
	if library == nil {
		return
	}
	version, err := library.ImportDatasetVersion(c.Request.Context(), request.DatasetID, bundle)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Unable to persist evaluation dataset version"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true, "data": version,
		"evaluation_dataset_id": "jsonl:" + version.DatasetID + ":" + version.Version,
	})
}

// ListEvaluationDatasets lists bounded metadata for the administrator's workspace.
func (e *EvaluationHandler) ListEvaluationDatasets(c *gin.Context) {
	id := c.Query("dataset_id")
	if id != "" && !evaldata.ValidName(id) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid evaluation dataset name"})
		return
	}
	library := e.datasetLibrary(c)
	if library == nil {
		return
	}
	rows, err := library.ListDatasetVersions(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Unable to list evaluation dataset versions"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows, "limit": 100})
}

// ExportEvaluationDataset returns a specific integrity-checked JSONL version.
func (e *EvaluationHandler) ExportEvaluationDataset(c *gin.Context) {
	id, version := c.Param("dataset_id"), c.Param("version")
	if !evaldata.ValidName(id) || !evaldata.ValidVersion(version) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid evaluation dataset version"})
		return
	}
	library := e.datasetLibrary(c)
	if library == nil {
		return
	}
	bundle, err := library.GetDatasetVersion(c.Request.Context(), id, version)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Evaluation dataset version not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Unable to read evaluation dataset version"})
		return
	}
	questions, corpus, err := bundle.Export()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Evaluation dataset integrity validation failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"dataset_id": id, "version": version, "schema_version": bundle.SchemaVersion,
		"questions_jsonl": string(questions), "corpus_jsonl": string(corpus),
	}})
}
