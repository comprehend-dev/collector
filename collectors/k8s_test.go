package collectors

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"
	"k8s.io/utils/ptr"
)

var named = metav1.ObjectMeta{Namespace: "shop", Name: "thing"}

var podSpec = corev1.PodSpec{Containers: []corev1.Container{{Name: "main", Image: "example/main:1"}}}

// collectOne collects from a cluster holding just the given object, and returns it the way
// ingestion gets to see it: the only element of the named list in the JSON.
func collectOne(t *testing.T, list string, object runtime.Object) map[string]any {
	t.Helper()

	collector := KubernetesCollector{
		namespace: "shop", clusterHost: "https://cluster",
		clientSet: fake.NewSimpleClientset(object), metricsClientSet: metricsfake.NewSimpleClientset(),
	}
	model, err := collector.Collect()
	require.NoError(t, err)
	encoded, err := model.ToJSON()
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(encoded, &payload))
	require.Len(t, payload[list], 1)
	return payload[list].([]any)[0].(map[string]any)
}

func TestPodStartTime(t *testing.T) {
	started := metav1.NewTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	pod := collectOne(t, "pods", &corev1.Pod{ObjectMeta: named, Spec: podSpec,
		Status: corev1.PodStatus{Phase: corev1.PodRunning, StartTime: &started}})
	assert.Equal(t, "2026-01-02T03:04:05Z", pod["startTime"])
}

// Every pod is like this for a moment, and one that fits no node stays so.
func TestPodNoNodeHasTaken(t *testing.T) {
	pod := collectOne(t, "pods", &corev1.Pod{ObjectMeta: named, Spec: podSpec,
		Status: corev1.PodStatus{Phase: corev1.PodPending}})
	assert.Equal(t, "Pending", pod["phase"])
	assert.NotContains(t, pod, "startTime")
}

func TestPodWithoutLabels(t *testing.T) {
	pod := collectOne(t, "pods", &corev1.Pod{ObjectMeta: named, Spec: podSpec})
	assert.Equal(t, map[string]any{}, pod["labels"])
}

// A job that works through a queue sets no completions, and Kubernetes adds none.
func TestJobWithoutCompletions(t *testing.T) {
	job := collectOne(t, "jobs", &batchv1.Job{ObjectMeta: named, Spec: batchv1.JobSpec{
		Parallelism: ptr.To(int32(2)),
		Suspend:     ptr.To(false),
		Selector:    &metav1.LabelSelector{MatchLabels: map[string]string{"job": "thing"}},
		Template:    corev1.PodTemplateSpec{Spec: podSpec},
	}})
	assert.EqualValues(t, 2, job["parallelism"])
	assert.NotContains(t, job, "completions")
	assert.Equal(t, map[string]any{"matchLabels": map[string]any{"job": "thing"}}, job["selector"])
}

// The least a cron job can say, as Kubernetes returns it: the job template gets no defaults.
func TestMinimalCronJob(t *testing.T) {
	cronJob := collectOne(t, "cronjobs", &batchv1.CronJob{ObjectMeta: named, Spec: batchv1.CronJobSpec{
		Schedule: "0 3 * * *",
		Suspend:  ptr.To(false),
		JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{
			Template: corev1.PodTemplateSpec{Spec: podSpec},
		}},
	}})
	assert.Equal(t, "0 3 * * *", cronJob["schedule"])
	assert.NotContains(t, cronJob, "timezone")

	// ingestion requires this spelling, and objects for the selector and the labels.
	require.Contains(t, cronJob, "jobTemplate")
	jobTemplate := cronJob["jobTemplate"].(map[string]any)
	assert.Equal(t, map[string]any{"matchLabels": map[string]any{}}, jobTemplate["selector"])
	template := jobTemplate["template"].(map[string]any)
	assert.Equal(t, map[string]any{}, template["labels"])
	assert.Equal(t, "example/main:1", template["containers"].([]any)[0].(map[string]any)["image"])
}

func TestCronJobTimeZone(t *testing.T) {
	cronJob := collectOne(t, "cronjobs", &batchv1.CronJob{ObjectMeta: named, Spec: batchv1.CronJobSpec{
		Schedule: "0 3 * * *",
		TimeZone: ptr.To("Europe/Prague"),
	}})
	assert.Equal(t, "Europe/Prague", cronJob["timezone"])
}
