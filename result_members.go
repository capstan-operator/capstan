package operator

import (
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type memberObjects struct {
	member string
	objs   []client.Object
}

// To records objects to server-side apply in the member cluster.
// On a controller with Members, a result with Apply or To is the full desired state: it deletes the objects of the subject that it does not list, in every member.
// Apply() or To("eu-1") with no objects deletes the objects of the subject in all members.
// The controller must declare Members, and the kind of each object must be declared with OwnsInMembers.
func To(member string, objs ...client.Object) *Result {
	return (&Result{}).To(member, objs...)
}

// To records objects to server-side apply in the member cluster. The function To describes the rules.
func (r *Result) To(member string, objs ...client.Object) *Result {
	if i := slices.IndexFunc(r.toMembers, func(m memberObjects) bool { return m.member == member }); i >= 0 {
		r.toMembers[i].objs = append(r.toMembers[i].objs, objs...)

		return r
	}
	r.toMembers = append(r.toMembers, memberObjects{member: member, objs: objs})

	return r
}

// AppliedTo returns the objects recorded by To for the member.
func (r *Result) AppliedTo(member string) []client.Object {
	for _, m := range r.toMembers {
		if m.member == member {
			return m.objs
		}
	}

	return nil
}

func (r *Result) prunesMembers() bool {
	return (r.applies || len(r.toMembers) > 0) && !r.keep && (r.readiness == nil || r.readiness.Status == metav1.ConditionTrue)
}

func (r *Result) memberObjectCount() int {
	n := 0
	for _, m := range r.toMembers {
		n += len(m.objs)
	}

	return n
}
