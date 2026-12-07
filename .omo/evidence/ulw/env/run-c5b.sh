cd "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator" && {
kubectl port-forward -n omo-system svc/omo-controlplane 18080:80 >/tmp/pfH.log 2>&1 & PF=$!
kubectl port-forward -n omo-system svc/seaweedfs 18333:8333 >/tmp/sw2.log 2>&1 & SW=$!
sleep 9
echo "== port-forward logs:"; tail -2 /tmp/pfH.log; tail -2 /tmp/sw2.log
LOGIN=$(curl -s -X POST http://127.0.0.1:18080/api/v1/auth/login -H "Content-Type: application/json" -d '{"email":"env@example.test","password":"{{SECRET_2yekk2yg}}"}')
echo "== login response head: $(echo "$LOGIN" | head -c 80)"
TOKEN=$(echo "$LOGIN" | sed -n 's/.*"accessToken":"\([^"]*\)".*/\1/p')
echo "== token length: ${#TOKEN}"
echo
echo "== artifact list via product API"
curl -s -w "\nstatus=%{http_code}\n" "http://127.0.0.1:18080/api/v1/tasks/tsk_1796655258532272800_f0d4614e/artifacts" -H "Authorization: Bearer $TOKEN"
echo
echo "== download route"
DL=$(curl -s -w "\nstatus=%{http_code}" "http://127.0.0.1:18080/api/v1/artifacts/art_env_c5_1/download" -H "Authorization: Bearer $TOKEN")
echo "$DL"
URL=$(echo "$DL" | sed -n 's/.*"url":"\([^"]*\)".*/\1/p')
echo
if [ -n "$URL" ]; then
  LOCAL=$(echo "$URL" | sed 's#http://seaweedfs.omo-system.svc:8333#http://127.0.0.1:18333#')
  curl -s -o /tmp/artifact-body.txt -w "download status=%{http_code} bytes=%{size_download}\n" "$LOCAL"
  echo "== body:"; cat /tmp/artifact-body.txt
else
  echo "NO PRESIGNED URL RETURNED"
fi
echo
echo "== unauthenticated download must be rejected"
curl -s -o /dev/null -w "status=%{http_code}\n" "http://127.0.0.1:18080/api/v1/artifacts/art_env_c5_1/download"
kill $PF $SW 2>/dev/null; wait $PF $SW 2>/dev/null
} | tee "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator/.omo/evidence/ulw/env/c5-artifact-s3.txt"