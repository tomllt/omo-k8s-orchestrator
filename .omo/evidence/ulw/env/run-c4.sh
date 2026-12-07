cd "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator" && {
kubectl delete pod -n omo-system -l app.kubernetes.io/name=omo-worker --ignore-not-found >/dev/null 2>&1
kubectl delete pod worker-debug -n omo-system --ignore-not-found >/dev/null 2>&1
sleep 3
kubectl port-forward -n omo-system svc/omo-controlplane 18080:80 >/tmp/pf9.log 2>&1 & PF=$!
sleep 6
TOKEN=$(curl -s -X POST http://127.0.0.1:18080/api/v1/auth/login -H "Content-Type: application/json" -d '{"email":"env@example.test","password":"{{SECRET_2yekk2yg}}"}' | sed -n 's/.*"accessToken":"\([^"]*\)".*/\1/p')
echo "== login token length ${#TOKEN}"
SUB=$(curl -s -X POST http://127.0.0.1:18080/api/v1/projects/prj_env/tasks -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -H "Idempotency-Key: env-obs-2" -d '{"description":"observation probe","repoUrl":"https://example.test/env.git","category":"code"}')
echo "== submit: $SUB"
TASK=$(echo "$SUB" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
echo
echo "== bounded wait for a ready worker container"
for i in $(seq 1 30); do
  RS=$(kubectl get pod -n omo-system -l app.kubernetes.io/name=omo-worker -o jsonpath='{.items[0].status.containerStatuses[0].ready}' 2>/dev/null)
  echo "  t=${i}0s ready=$RS"
  [ "$RS" = "true" ] && break
  sleep 5
done
echo
echo "== worker logs"
kubectl logs -n omo-system -l app.kubernetes.io/name=omo-worker --tail=15 2>&1
echo
echo "== authenticated SSE snapshot (bounded 20s)"
timeout 20 curl -sN "http://127.0.0.1:18080/api/v1/tasks/$TASK/stream" -H "Authorization: Bearer $TOKEN" -H "Accept: text/event-stream" | head -c 1800
echo
echo "== unauthenticated SSE must be rejected"
curl -s -o /dev/null -w "status=%{http_code}\n" "http://127.0.0.1:18080/api/v1/tasks/$TASK/stream"
echo
echo "== task events in Postgres"
kubectl exec -n omo-system deploy/postgres -- psql -U omo -d omo -tAc "select cursor||' '||type||' '||coalesce(summary,'') from task_events where task_id='$TASK' order by cursor" 2>&1 | head -25
kill $PF 2>/dev/null; wait $PF 2>/dev/null
} | tee "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator/.omo/evidence/ulw/env/c4-worker-observations.txt"