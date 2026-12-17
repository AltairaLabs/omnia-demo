{{- /*
Snippets more than one demo action shares (profiles/larkmere-mutual.yaml
actions.items). They are the Makefile's canary and canary-reset recipes with
its variables filled in: CANARY_NS larkmere-mutual, CANARY_AGENT pii-chat,
CANARY_WAYPOINT waypoint. canaryStart expects $version (e.g. 2.1) set before it.
*/}}
{{- define "omnia-demo.actionsCanaryStart" -}}
slug="${version//./-}"
kubectl -n larkmere-mutual get promptpack "pii-chat-pack-v$slug" -o name >/dev/null
# One gate for every version and run: it counts only this agent's candidate
# results since the rollout started (Omnia #3997).
evaldef="$(kubectl -n larkmere-mutual get rolloutanalysis/card-support-gate -o jsonpath='{.spec.metrics[0].provider.arenaEval.evalDef}')"
gate='{"analysis":{"templateName":"card-support-gate"}}'
patch="$(jq -n -c --arg ver "$version.0" --arg wp waypoint --argjson gate "$gate" '{spec: {rollout: {
  candidate: {promptPackRef: {name: "pii-chat-pack", version: $ver}},
  steps: [{setWeight: 20}, $gate, {setWeight: 50}, $gate, {setWeight: 100}, $gate],
  rollback: {mode: "automatic"},
  trafficRouting: {mode: "mesh", mesh: {waypoint: $wp}}}}}')"
echo "Rolling out member assistant $version.0 to pii-chat: 20%, 50%, 100%, gated by the judge ($evaldef)"
kubectl -n larkmere-mutual patch agentruntime pii-chat --type merge -p "$patch" >/dev/null
kubectl -n larkmere-mutual scale deploy card-callers --replicas=1 >/dev/null
echo "Callers started. Watch the agent's rollout in the dashboard, or press Canary status."
{{- end }}

{{- define "omnia-demo.actionsCanaryReset" -}}
kubectl -n larkmere-mutual scale deploy card-callers --replicas=0 >/dev/null
# End a live rollout the documented way: a candidate equal to the spec is a
# rollback, and the controller returns its routing to stable and removes the
# canary. Dropping spec.rollout instead leaves the operator-owned
# VirtualService sending the last weight to a canary with no pods (503s).
if [[ -n "$(kubectl -n larkmere-mutual get agentruntime pii-chat -o jsonpath='{.spec.rollout.candidate}')" ]]; then
  ref="$(kubectl -n larkmere-mutual get agentruntime pii-chat -o jsonpath='{.spec.promptPackRef}')"
  kubectl -n larkmere-mutual patch agentruntime pii-chat --type merge \
    -p "{\"spec\":{\"rollout\":{\"candidate\":{\"promptPackRef\":$ref}}}}" >/dev/null
  echo "Rolling back the live canary..."
  until ! kubectl -n larkmere-mutual get deploy pii-chat-canary >/dev/null 2>&1; do sleep 5; done
fi
kubectl -n larkmere-mutual patch agentruntime pii-chat --type merge \
  -p '{"spec":{"rollout":null,"promptPackRef":{"name":"pii-chat-pack","version":"1.0.0"}}}' >/dev/null
# Wait for the stable Deployment to settle: a canary started while it is
# still rolling (2.0.0 back to 1.0.0) raced it.
sleep 3
kubectl -n larkmere-mutual rollout status deploy/pii-chat --timeout=300s >/dev/null
echo "pii-chat back on 1.0.0, no rollout, callers stopped"
{{- end }}
