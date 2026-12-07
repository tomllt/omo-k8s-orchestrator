cd "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator" && {
echo "== before"
kubectl get all -n omo-system 2>&1 | head -12
echo
echo "== deleting workloads"
kubectl delete deployment omo-controlplane -n omo-system --ignore-not-found
kubectl delete deployment postgres -n omo-system --ignore-not-found
kubectl delete deployment seaweedfs -n omo-system --ignore-not-found
kubectl delete job s3-bucket-init -n omo-system --ignore-not-found
kubectl delete pod -n omo-system -l app.kubernetes.io/name=omo-worker --ignore-not-found
kubectl delete pod worker-debug -n omo-system --ignore-not-found
kubectl delete secret -n omo-system -l omo.dev/attempt-id --ignore-not-found
echo
echo "== read-back: remaining objects in omo-system"
kubectl get all,secret,configmap,pvc -n omo-system 2>&1 | head -20
echo
echo "== namespace still present (kept for reuse):"
kubectl get namespace omo-system -o name
}