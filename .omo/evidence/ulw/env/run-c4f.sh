cd "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator" && {
pkill -f "port-forward" >/dev/null 2>&1
sleep 2
kubectl port-forward -n omo-system svc/omo-controlplane 18180:80 >/tmp/pfM.log 2>&1 & PF=$!
POD=$(kubectl get pod -n omo-system -l app.kubernetes.io/name=omo-worker -o jsonpath='{.items[0].metadata.name}')
kubectl port-forward -n omo-system pod/$POD 18181:8080 >/tmp/pfN.log 2>&1 & PF2=$!
sleep 9
TOKEN=$(curl -s -X POST http://127.0.0.1:18180/api/v1/auth/login -H "Content-Type: application/json" -d '{"email":"env@example.test","password":"{{SECRET_2yekk2yg}}"}' | sed -n 's/.*"accessToken":"\([^"]*\)".*/\1/p')
WT=$(kubectl get secret -n omo-system omo-controlplane-secrets -o jsonpath='{.data.worker-api-token}' | base64 -d)
WATT=$(kubectl get pod -n omo-system -l app.kubernetes.io/name=omo-worker -o jsonpath='{.items[0].metadata.labels.omo\.dev/attempt-id}')
echo "== worker Pod: $POD   attempt: $WATT"
echo "== restarts: $(kubectl get pod -n omo-system $POD -o jsonpath='{.status.containerStatuses[0].restartCount}')   ready: $(kubectl get pod -n omo-system $POD -o jsonpath='{.status.containerStatuses[0].ready}')"
echo "== worker /healthz: $(curl -s http://127.0.0.1:18181/healthz)"
echo "== worker /readyz ready flag: $(curl -s http://127.0.0.1:18181/readyz | head -c 60)"
echo "== worker /v1/tasks without token: $(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:18181/v1/tasks -H 'Content-Type: application/json' -d '{}')"
echo
echo "== POST a real bash task to the in-cluster worker gateway"
curl -s -X POST http://127.0.0.1:18181/v1/tasks -H "Authorization: Bearer $WT" -H "Content-Type: application/json" -d '{"taskId":"obs-proof-5","mode":"bash","command":"echo OBS_PROOF_STEP_1 && sleep 0.2 && echo OBS_PROOF_STEP_2"}' -w "\nstatus=%{http_code}\n"
echo
sleep 12
echo "== the worker task result"
curl -s http://127.0.0.1:18181/v1/tasks/obs-proof-5 -H "Authorization: Bearer $WT"; echo
echo
echo "== observations the control plane accepted for this attempt"
kubectl exec -n omo-system deploy/postgres -- psql -U omo -d omo -tAc "select cursor||' '||type||' '||coalesce(payload::text,'') from task_events where attempt_id='$WATT' order by cursor" 2>&1 | cut -c1-190
echo
TASK=$(kubectl exec -n omo-system deploy/postgres -- psql -U omo -d omo -tAc "select task_id from task_events where attempt_id='$WATT' limit 1" | tr -d ' ')
echo "== the same events on the authenticated SSE stream (task $TASK)"
timeout 12 curl -sN "http://127.0.0.1:18180/api/v1/tasks/$TASK/stream?lastEventId=3" -H "Authorization: Bearer $TOKEN" -H "Accept: text/event-stream" | head -c 1500
echo
echo "== unauthenticated SSE status: $(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:18180/api/v1/tasks/$TASK/stream")"
kill $PF $PF2 2>/dev/null; wait $PF $PF2 2>/dev/null
} > "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator/.omo/evidence/ulw/env/c4-worker-observations.txt" 2>&1