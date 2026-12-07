cd "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator" && {
kubectl port-forward -n omo-system deploy/postgres 15432:5432 >/tmp/pg1.log 2>&1 & PG=$!
kubectl port-forward -n omo-system svc/seaweedfs 18333:8333 >/tmp/sw1.log 2>&1 & SW=$!
kubectl port-forward -n omo-system svc/omo-controlplane 18080:80 >/tmp/pfG.log 2>&1 & PF=$!
sleep 8
echo "== object store bucket listing before upload"
S3KEY=$(kubectl get secret -n omo-system omo-controlplane-secrets -o jsonpath='{.data.s3-access-key}' | base64 -d)
S3SEC=$(kubectl get secret -n omo-system omo-controlplane-secrets -o jsonpath='{.data.s3-secret-key}' | base64 -d)
export DATABASE_URL="postgres://omo:omopass@127.0.0.1:15432/omo?sslmode=disable"
export S3_ENDPOINT="http://127.0.0.1:18333" S3_BUCKET="omo-artifacts" S3_REGION="us-east-1"
export S3_ACCESS_KEY="$S3KEY" S3_SECRET_KEY="$S3SEC" S3_PATH_STYLE="true"
export ART_ID="art_env_c5_1" TASK_ID="tsk_1796655258532272800_f0d4614e" ATTEMPT_ID="att_init_tsk_1796655258532272800_f0d4614e" STAMP="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
echo "== uploading through the real S3 client"
./controlplane/.tmp/artprobe/artprobe.exe
echo
TOKEN=$(curl -s -X POST http://127.0.0.1:18080/api/v1/auth/login -H "Content-Type: application/json" -d '{"email":"env@example.test","password":"{{SECRET_2yekk2yg}}"}' | sed -n 's/.*"accessToken":"\([^"]*\)".*/\1/p')
echo "== artifact list via product API"
curl -s "http://127.0.0.1:18080/api/v1/tasks/tsk_1796655258532272800_f0d4614e/artifacts" -H "Authorization: Bearer $TOKEN"
echo; echo
echo "== download route"
DL=$(curl -s "http://127.0.0.1:18080/api/v1/artifacts/art_env_c5_1/download" -H "Authorization: Bearer $TOKEN")
echo "$DL"
URL=$(echo "$DL" | sed -n 's/.*"url":"\([^"]*\)".*/\1/p')
echo
echo "== fetching the presigned URL (rewritten to the local port-forward)"
LOCAL=$(echo "$URL" | sed 's#http://seaweedfs.omo-system.svc:8333#http://127.0.0.1:18333#')
curl -s -o /tmp/artifact-body.txt -w "download status=%{http_code} bytes=%{size_download}\n" "$LOCAL"
echo "== body:"; cat /tmp/artifact-body.txt
echo
echo "== unauthenticated download must be rejected"
curl -s -o /dev/null -w "status=%{http_code}\n" "http://127.0.0.1:18080/api/v1/artifacts/art_env_c5_1/download"
kill $PG $SW $PF 2>/dev/null; wait $PG $SW $PF 2>/dev/null
} | tee "C:/Users/Administrator/workspaces/github-tomllt/omo-k8s-orchestrator/.omo/evidence/ulw/env/c5-artifact-s3.txt"