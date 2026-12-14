package operator

import (
	"cmp"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const nameLabel = "app.kubernetes.io/name"

type workload struct {
	serviceAccount *corev1.ServiceAccount
	bindings       []runtime.Object
	service        *corev1.Service
	deployment     *appsv1.Deployment
}

func workloadOf(opts Options, target deployment, roles []runtime.Object, webhooks bool) workload {
	labels := map[string]string{nameLabel: opts.Name}
	serviceAccount := &corev1.ServiceAccount{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ServiceAccount"},
		ObjectMeta: metav1.ObjectMeta{Name: opts.Name, Namespace: target.namespace, Labels: labels},
	}
	w := workload{
		serviceAccount: serviceAccount,
		bindings:       roleBindingsOf(roles, serviceAccount, labels),
		deployment:     deploymentOf(opts, target, labels, webhooks),
	}
	if webhooks {
		w.service = &corev1.Service{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
			ObjectMeta: metav1.ObjectMeta{Name: target.service, Namespace: target.namespace, Labels: labels},
			Spec: corev1.ServiceSpec{
				Selector: labels,
				Ports:    []corev1.ServicePort{{Name: "webhook", Port: 443, TargetPort: intstr.FromString("webhook")}},
			},
		}
	}

	return w
}

func roleBindingsOf(roles []runtime.Object, subject *corev1.ServiceAccount, labels map[string]string) []runtime.Object {
	subjects := []rbacv1.Subject{{Kind: "ServiceAccount", Name: subject.Name, Namespace: subject.Namespace}}
	var out []runtime.Object
	for _, obj := range roles {
		switch role := obj.(type) {
		case *rbacv1.ClusterRole:
			out = append(out, &rbacv1.ClusterRoleBinding{
				TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "ClusterRoleBinding"},
				ObjectMeta: metav1.ObjectMeta{Name: role.Name, Labels: labels},
				RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: role.Name},
				Subjects:   subjects,
			})
		case *rbacv1.Role:
			out = append(out, &rbacv1.RoleBinding{
				TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"},
				ObjectMeta: metav1.ObjectMeta{Name: role.Name, Namespace: role.Namespace, Labels: labels},
				RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: role.Name},
				Subjects:   subjects,
			})
		}
	}

	return out
}

func deploymentOf(opts Options, target deployment, labels map[string]string, webhooks bool) *appsv1.Deployment {
	replicas := int32(1)
	ports := []corev1.ContainerPort{
		{Name: "metrics", ContainerPort: metricsPort},
		{Name: "health", ContainerPort: healthPort},
	}
	if webhooks {
		replicas = 2
		ports = append(ports, corev1.ContainerPort{Name: "webhook", ContainerPort: webhookPort})
	}
	env := []corev1.EnvVar{
		{Name: "POD_NAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"}}},
		{Name: "POD_NAMESPACE", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"}}},
	}
	if target.service != opts.Name {
		env = append(env, corev1.EnvVar{Name: "WEBHOOK_SERVICE", Value: target.service})
	}
	if target.watchNamespace != "" {
		env = append(env, corev1.EnvVar{Name: "WATCH_NAMESPACE", Value: target.watchNamespace})
	}
	probe := func(path string) *corev1.Probe {
		return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromString("health")}}}
	}

	return &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: opts.Name, Namespace: target.namespace, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					ServiceAccountName: opts.Name,
					SecurityContext:    &corev1.PodSecurityContext{RunAsNonRoot: ptr.To(true), RunAsUser: ptr.To(int64(65532))},
					Containers: []corev1.Container{{
						Name:           "operator",
						Image:          cmp.Or(target.image, opts.Name+":dev"),
						Env:            env,
						Ports:          ports,
						LivenessProbe:  probe("/healthz"),
						ReadinessProbe: probe("/readyz"),
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: ptr.To(false),
							ReadOnlyRootFilesystem:   ptr.To(true),
							Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
						},
						VolumeMounts: []corev1.VolumeMount{{Name: "tmp", MountPath: "/tmp"}},
					}},
					Volumes: []corev1.Volume{{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
				},
			},
		},
	}
}
