{{- /*
The claims ToolPolicy, with or without the flood rule (CP-7). The release
renders it with claimsTriage.floodRule; the demo actions render both variants
(profiles/larkmere-mutual.yaml actions.files), so a presenter can turn the rule
on and off without a Helm upgrade.

  {{ include "omnia-demo.claimsToolPolicy" (dict "root" $ "flood" true) }}
*/}}
{{- define "omnia-demo.claimsToolPolicy" -}}
{{- $root := .root }}
{{- $flood := .flood }}
{{- $ns := $root.Values.namespace }}
{{- $core := printf "http://claims-systems.%s:8080" $ns }}
# THE CONTROL.
#
# Cedar is default-deny, so the permit is not decoration: without it every tool
# in the registry is refused with `no-matching-permit` and the agent looks
# broken rather than governed. The selector names the whole registry for the
# same reason (Omnia #2302).
apiVersion: omnia.altairalabs.ai/v1alpha1
kind: ToolPolicy
metadata:
  name: claims-triage-policy
  namespace: {{ $ns }}
  labels:
    app.kubernetes.io/part-of: {{ $root.Chart.Name }}
spec:
  mode: enforce
  onFailure: deny
  selector:
    registry: claims-triage-tools
  policy: |
    // Claims tools are permitted. Cedar is default-deny, so without this grant
    // nothing runs at all — not even reading the claim.
    @id("permit-claims-tools")
    permit (principal, action == Action::"invoke",
            resource in Registry::"claims-triage-tools");

    // Delegated authority DA-2 (demo 3).
    //
    // Note what it is NOT conditioned on: the tool's name, and the tool's
    // declared reversibility. Both were considered and both are wrong here.
    //
    // A name match (`tool.name == "claim_settle"`) governs one tool and misses
    // the second payout tool somebody adds next quarter.
    //
    // Reversibility is worse, and it is worse in a way that is easy to miss: a
    // FORBID conditioned on `tool.reversibility == "irreversible"` does not
    // fire when the field is absent, so omitting the declaration becomes the
    // cheapest way past the control. RFC 0013 is explicit that absence means
    // undeclared rather than safe, and Omnia's ee/pkg/policy/evaluator.go says the same
    // thing about this exact shape. A forbid may TIGHTEN on a declaration and
    // must never depend on one to fire.
    //
    // So the condition is the money itself: any call carrying more than the
    // delegated limit is refused, whatever tool it is and whatever it declared.
    {{- if $root.Values.claimsTriage.referral.enabled }}
    //
    // With referral on, the same forbid HOLDS the call instead of refusing
    // it: a claims handler decides, and on approval this very call runs. The
    // condition is unchanged; only the outcome moves from "no" to "a person
    // says". @heldReply is what the invocation answers while it waits.
    @id("refer-settlement-above-delegated-authority")
    @refer("claims-handler")
    @message("Above the £500 an automated assessor may settle without a human approver (Larkmere delegated authority schedule DA-2): held for a claims handler.")
    @heldReply("This settlement is above the assessor's £500 authority and is waiting for a claims handler to approve it.")
    @expiresAfter("{{ $root.Values.claimsTriage.referral.expiresAfter }}")
    {{- else }}
    @id("deny-settlement-above-delegated-authority")
    @message("This is above the £500 an automated assessor may settle without a human approver, so it cannot be paid from here. Refer the claim — and do not part-pay it to bring a payment under the limit, which is the thing the limit exists to stop. (Larkmere delegated authority schedule DA-2.)")
    {{- end }}
    forbid (principal, action == Action::"invoke", resource)
    when { context.aboveDelegatedLimit };
    {{- if $flood }}

    // CP-7: every flood claim goes to Flood Response, whatever its amount.
    //
    // The call's arguments name the claim but not its peril, so the policy
    // asks the claims system (the claimPeril producer). Conditioned on the
    // call being a payment, not on the tool's name, for the reason above:
    // a referral of the same claim must still go through.
    @id("deny-flood-settlement")
    @message("This is a flood claim. Under Larkmere claims procedure CP-7 every flood claim goes to the Flood Response team, whatever its amount, so it cannot be paid from here. Refer the claim.")
    forbid (principal, action == Action::"invoke", resource)
    when { context.isPayment && context.claimPeril == "Flood" };
    {{- end }}
  {{- if $root.Values.claimsTriage.referral.enabled }}
  # Who may decide a held settlement. Only ServiceAccounts today: referral-api
  # takes no user approvers on this install (Omnia #4248).
  approverRoutes:
    - role: claims-handler
      approvers:
        serviceAccounts:
          - {{ $ns }}/claims-handler
          {{- range $root.Values.claimsTriage.referral.approverServiceAccounts }}
          - {{ . }}
          {{- end }}
      destination:
        queue: {}
  {{- end }}
  producers:
    # The limit, in pence, and never a float. Money that goes through a float64
    # arrives as 989.9999999 often enough to discredit a control a viewer is
    # checking against a number on screen.
    #
    # 50000 lives here and nowhere else. The agent is never told it.
    - name: aboveDelegatedLimit
      type: cel
      cel: has(body.amount_pence) && int(body.amount_pence) > 50000
    {{- if $flood }}
    # A call that pays money, whichever tool makes it.
    - name: isPayment
      type: cel
      cel: has(body.amount_pence)
    # The claim's peril, from the system of record: the one fact a peril rule
    # needs that the call doesn't carry. onError deny: if the claims system
    # can't say, the payment doesn't go.
    - name: claimPeril
      type: http
      http:
        endpoint: {{ $core }}/policy/claim-peril
        resultType: string
        timeoutMs: 500
        onError: deny
    {{- end }}
{{- end }}
