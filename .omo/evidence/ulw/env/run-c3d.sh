cd "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator" && {
POD=$(kubectl get pod -n omo-system -l app.kubernetes.io/name=omo-worker -o jsonpath='{.items[0].metadata.name}')
echo "== the hardened Pod the real apiserver accepted and ran"
echo "$POD"
echo
echo "== pod securityContext (pod-level fields only)"
kubectl get pod -n omo-system $POD -o jsonpath='{.spec.securityContext}'; echo
echo
echo "== container securityContext (readOnlyRootFilesystem lives here)"
kubectl get pod -n omo-system $POD -o jsonpath='{.spec.containers[0].securityContext}'; echo
echo
echo "== volumes and mounts"
kubectl get pod -n omo-system $POD -o jsonpath='{.spec.volumes}'; echo
kubectl get pod -n omo-system $POD -o jsonpath='{.spec.containers[0].volumeMounts}'; echo
echo
echo "== automountServiceAccountToken"
kubectl get pod -n omo-system $POD -o jsonpath='{.spec.automountServiceAccountToken}'; echo
echo
echo "== state after the fixes"
kubectl get pod -n omo-system $POD
echo
echo "== leaf Secret created before the Pod"
kubectl get secret -n omo-system -l omo.dev/attempt-id -o name | head -3
} | tee "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator/.omo/evidence/ulw/env/c3d-hardened-pod-final.txt"