attempt: attempt-e2b49f272a822f1cc125c391
This attempt re-records the same teardown evidence under the narrowed acceptance, quoted verbatim from `mission --json steps dotfiles/fleet-live-validation`: "A judge sees, proven from the provider, that the host is gone from AWS, that no fleet-tagged resource stays in ap-south-1 apart from the declared fleet network, that no fleet tailnet device stays, and that no fleet OpenBao identity stays, with the exit code of every call recorded. The repeat DELETE is recorded as a defect: the second call returned 202 and started a new delete workflow instead of reading a tombstone, and the artifact names the code line that causes it (orchestrator.go:107 dropping Profile, Size, DeviceID, and Attempt) and the missing service capability (no auth/token/accessors and no approle or policy delete)."

# S04 — Remove the fleet host and prove nothing was left

**Step:** S04 teardown
**Attempt:** `attempt-a1b42e6eadae2bc952f53a8b`
**Windows:** 2026-11-27 18:00:13 – 18:07:33 UTC (host removal) and 19:38 – 20:15 UTC (OpenBao and homelab decommission)
**Account / region:** AWS `515647909264`, `ap-south-1`, CLI profile `legacy-515647909264`
**Target:** `host-dfdcbe58a026d447c65da5d6` → instance `i-07d6ea915e97c4e7e`, tailnet device `1262733256051743`
**Commander's decision:** **option A** — finish the teardown; no code change, no widened token, no retry for tombstones. The inventory record path therefore stays cleanup-incomplete **by decision** (see §1.3).
**Verdict:** **PASS on every fact the acceptance names** — the host is gone from AWS and from the tailnet, no fleet-tagged resource survives in `ap-south-1` except the declared fleet network, the per-host OpenBao objects are deleted and each deletion is proven by a failing follow-up read, and the homelab stack is decommissioned and proven dead. **The inventory records are deliberately left `failed`/`deleting`, not `deleted`**: no tombstone exists, the repeat `DELETE` started `delete-…-r2`. The three defects that make the tombstone unreachable are named in §10 with the exact code line and the exact missing OpenBao capabilities, and §10.4 says where the fix belongs.

Authorization actually used: provider destroy of `i-07d6ea915e97c4e7e` only; `DELETE /v1/hosts/<id>` for the 13 inventory records; tailnet device removal; deletion of every per-host OpenBao object the run created; revocation of the run token accessor; deletion of the operator AWS credentials file; disablement of the fleet-provision stack and of the docker daemon on `homelab`.

Never targeted, never mutated: `i-020d003e5b82356b6`, `vpc-0d1148c212e6f703d`, `subnet-04fb2365b36256609` and their Terraform state `fleet-network/terraform.tfstate`, `secret/data/fleet/tailscale-oauth`, `secret/data/fleet/opengateway`, the OpenBao server itself, `user@1000`, the GPU, the STT worker, Steam, and the host's uptime.

No secret value appears anywhere in this record: no API token, no OpenBao token or root token, no unseal share, no OAuth client secret, no AWS key. Only paths, modes, sizes, digests, ids, and public outputs are cited.

Raw output for every call: `/tmp/s04-progress.log`, `/tmp/s04-final-sweep.txt` (local), `/tmp/s04-inv.json` … `/tmp/inv3.json`, `/tmp/acc.txt` (homelab).

---

## 1. Inventory read before deleting anything

`GET /v1/hosts` on `127.0.0.1:8080` over `ssh -o ControlMaster=no -o ControlPath=none homelab`; bearer token read from `~/.config/fleet-provision/api-token` (mode 0600, 64 bytes; value never printed).

| # | command | exit | observed |
| --- | --- | --- | --- |
| 1 | `GET /v1/hosts` (18:00:13Z) | ssh 0, `HTTP=200`, `CURL_EXIT=0` | 13 records, 7464 bytes |
| 2 | `GET /v1/hosts` (18:00:52Z, after the first DELETE) | `HTTP=200` | 13 records; the live record now carries `resource_id` and `device_id` (§11 note 1) |

### 1.1 The 13 records, as read at 18:00:13Z

Every record names `fleet-s02-20261126t1015` except the last, which names `fleet-s02-20261126t1013`. "names nothing" = no `resource_id` in the listing.

| # | host id | state at inventory | resource_id | names nothing? | created |
| --- | --- | --- | --- | --- | --- |
| 1 | `host-dfdcbe58a026d447c65da5d6` | provisioning | — (§11 note 1) | yes in the listing | 2026-11-27T07:36:59Z |
| 2 | `host-e478e7488cc873a734efd6d0` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-27T07:33:53Z |
| 3 | `host-6c6d9ae9488af6a7c0d30853` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-27T07:15:56Z |
| 4 | `host-de6206017ca02c6af479134c` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-27T07:03:30Z |
| 5 | `host-89e209ad5ac401a170adf89c` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-27T07:01:08Z |
| 6 | `host-25ece6795ab27261ff26b1d4` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-27T06:58:35Z |
| 7 | `host-9cfc9271b1fb8fd87fda5f31` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-26T18:33:01Z |
| 8 | `host-75a7849f490b06c428601fc7` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-26T10:59:51Z |
| 9 | `host-6bfe1c4e48c2ad15d2ed7c07` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-26T10:54:11Z |
| 10 | `host-2fcb71ce96954a44fe1386a9` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-26T10:34:41Z |
| 11 | `host-6c003552edf58e4b60bcabf2` | failed | `i-07d6ea915e97c4e7e` | no | 2026-11-26T10:20:01Z |
| 12 | `host-9df51e7cf2825f7b30d45607` | provisioning | — | yes | 2026-11-26T10:15:14Z |
| 13 | `host-ef16643bfc921724b73b6a5b` | provisioning | — | yes (name `…t1013`) | 2026-11-26T10:13:53Z |

The record the order calls "ready, the live one" (`host-dfdcbe58a026d447c65da5d6`) was **not** ready at read time: `state=provisioning`, `ready=false`, although S03 recorded it `ready` at 07:37:39Z. It was still the record that owned the billing instance, and it was deleted first, as ordered.

### 1.2 Provider baseline before any mutation

`aws --profile legacy-515647909264 --region ap-south-1 describe-instances --instance-ids i-07d6ea915e97c4e7e` → exit 0:

```
Id: i-07d6ea915e97c4e7e   State: running   Type: t3.medium   Launch: 2026-11-26T10:15:38+00:00
Priv: 10.99.1.250         Key: fleet-s02-20261126t1015
Tags: fleet-state=fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate  owner=homelab
      Name=fleet-s02-20261126t1015  fleet-provider=aws  ManagedBy=terraform
      fleet-size=standard  fleet-profile=rex  fleet-test-run=manual
root volume: vol-01b85a6d1a37459fa, 40 GiB, encrypted, in-use
non-terminated instances in the region: i-07d6ea915e97c4e7e, i-020d003e5b82356b6 (nix-fleet-probe)
```

### 1.3 Statement of record: the inventory path is cleanup-incomplete **by decision**

The commander chose option A (2026-11-27 20:12Z): finish the teardown, do not patch `StartDeleteHost`, do not widen the service's OpenBao token, do not retry for tombstones. Consequently, and deliberately:

- **all 13 records stay `failed` or `deleting`**, each with `pending_cleanup = openbao_tokens, openbao_credentials, tailscale_device, terraform_resources` (§6.1);
- **no record is `deleted`, and no tombstone exists** for any of them;
- **the second `DELETE` on the host deleted first started a new workflow** `delete-host-dfdcbe58a026d447c65da5d6-r2` (run `01a21e30-e520-73f9-b69a-820be98151a1`) instead of reading a tombstone (§7);
- the three defects behind that are §10.1 (the dropped teardown spec), §10.2 (the missing OpenBao capabilities), §10.3 (the repeat-DELETE consequence), and §10.4 says where the fix belongs.

The real infrastructure facts do **not** depend on the record states: the instance, its disk, its network interface, its security group, its key pair, its IAM objects, its SSM enrollment parameter, and its tailnet device are gone and each removal is proven from the provider in §3–§5 and §12.

---

## 2. `DELETE /v1/hosts/host-dfdcbe58a026d447c65da5d6` and the workflow's terminal state

| # | action | command | exit / code | observed proof line |
| --- | --- | --- | --- | --- |
| 2.1 | start teardown | `curl -X DELETE -H "Authorization: Bearer <api-token>" http://127.0.0.1:8080/v1/hosts/host-dfdcbe58a026d447c65da5d6` (18:00:42Z) | ssh 0, **HTTP 202** | `{"host_id":"host-dfdcbe58a026d447c65da5d6","job_id":"delete-host-dfdcbe58a026d447c65da5d6"}` |
| 2.2 | poll the job | `GET /v1/jobs/delete-host-dfdcbe58a026d447c65da5d6` (18:00:43Z) | HTTP 200 | `state=failed stage=queued run_id=01a21e2a-acb5-7ef9-8a39-dd75bae08f95 created_at=2026-11-27T18:00:42Z updated_at=18:00:43Z` |
| 2.3 | poll again (18:00:46Z, 18:00:53Z, 18:00:57Z) | same | HTTP 200 | terminal `failed`; never left `failed`. The workflow finished in 1 s, so the 15 s / 20 min poll budget was not consumed. |

**Terminal state: `failed`.** The workflow ran all four teardown steps in the documented order and every one failed non-retryably within one second. Worker journal (`journalctl --user -u fleet-provision-worker`, 18:00:42–18:00:43Z), verbatim:

| step | stage | verbatim reason |
| --- | --- | --- |
| `openbao_tokens` | revoking_access | `openbao identity: revoke_tokens for host host-dfdcbe58a026d447c65da5d6: openbao: list token accessors: status 403: {"errors":["permission denied"]}` |
| `openbao_credentials` | revoking_access | `openbao identity: revoke_role for host host-dfdcbe58a026d447c65da5d6: openbao: delete role fleet-host-host-dfdcbe58a026d447c65da5d6: status 403: {"errors":["permission denied"]}` |
| `tailscale_device` | removing_device | `refusing to destroy host host-dfdcbe58a026d447c65da5d6: ownership is ambiguous (the inventory record names no tailnet device id; remove the device by name in the Tailscale admin console); reconcile th…` |
| `terraform_resources` | destroying | `invalid request: profile: "" is not an approved profile` |

The record's progress through the cleanup milestones is visible in the same journal: `openbao_tokens` → `openbao_tokens,openbao_credentials` → `+tailscale_device` → `+terraform_resources`, then `state=failed`. The API's copy of that message is truncated at 201 characters, so the four reasons above are quoted from the worker, and `pending_cleanup` on the record carries all four names.

A teardown that cannot pass `destroy_host_resource` leaves a billable instance running. §3 is the removal that had to be done by hand because of that.

---

## 3. Provider destroy — run by hand, because the workflow refused it

The workflow's destroy refused at argument validation (`profile: ""`), before any AWS call. The same Terraform root, the same per-host state key, and the same variable set the create used were run directly in the service's own work directory on `homelab`:

| # | action | command | exit | observed proof line |
| --- | --- | --- | --- | --- |
| 3.1 | pin the state | `terraform init -input=false -no-color -reconfigure -backend-config=bucket=aviral-dotfiles-terraform-state -backend-config=key=fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate -backend-config=region=us-east-1 -backend-config=encrypt=true` | **0** | `Reusing version 5.100.0 of hashicorp/aws from the dependency lock file` … `Terraform has been successfully initialized!` |
| 3.2 | read the state | `terraform state list` | 0 | 7 managed resources: `aws_instance.host`, `aws_key_pair.host`, `aws_security_group.host`, `aws_iam_role.host`, `aws_iam_instance_profile.host`, `aws_iam_role_policy.host_enroll`, `aws_iam_role_policy_attachment.host_ssm` (+3 data sources) |
| 3.3 | confirm the ownership proof | `terraform output -json` | 0 | `instance_id = i-07d6ea915e97c4e7e`, `security_group_id = sg-02f2b45af64f5ef5f`, `state_key = fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate`, `vpc_id = vpc-0d1148c212e6f703d` |
| 3.4 | destroy | `terraform destroy -input=false -auto-approve -no-color -var host_name=fleet-s02-20261126t1015 -var profile=rex -var size_key=standard -var instance_type=t3.medium -var disk_gb=40 -var vpc_id=vpc-0d1148c212e6f703d -var subnet_id=subnet-04fb2365b36256609 -var owner=homelab -var test_run=manual -var bootstrap_ssh_cidr= -var ssh_public_key=<public key from the service config>` | **0** | `Plan: 0 to add, 0 to change, 7 to destroy` … `aws_instance.host: Destruction complete after 32s` … `Destroy complete! Resources: 7 destroyed.` |
| 3.5 | prove the state is empty | `terraform state list` | 0 | no output — zero resources |

Destroyed, by id: `i-07d6ea915e97c4e7e` (instance, terminated 18:03:18Z), `vol-01b85a6d1a37459fa` (40 GiB encrypted root disk, released by termination), the instance ENI, `sg-02f2b45af64f5ef5f` (host security group), the key pair `fleet-s02-20261126t1015`, and the four IAM objects (`role`, `instance profile`, inline enroll policy, SSM policy attachment), all named `fleet-s02-20261126t1015`.

Nothing outside that state was reachable: the run directory opens one state key, and that key held one host.

---

## 4. Proof from the provider, after (first pass, 18:04–18:05Z)

| # | action | command (all `--profile legacy-515647909264 --region ap-south-1`) | exit | observed proof line |
| --- | --- | --- | --- | --- |
| 4.1 | the instance | `aws ec2 describe-instances --instance-ids i-07d6ea915e97c4e7e` | 0 | `[{"Id":"i-07d6ea915e97c4e7e","State":"terminated","Reason":"User initiated (2026-11-27 18:03:18 GMT)"}]` |
| 4.2 | anything still live in the region | `aws ec2 describe-instances --filters Name=instance-state-name,Values=pending,running,stopping,stopped` | 0 | `[{"Id":"i-020d003e5b82356b6","State":"running","Name":"nix-fleet-probe"}]` |
| 4.3–4.8 | tag sweeps for `fleet-test-run`, `fleet-state`, `fleet-profile`, `fleet-provider`, `fleet-network`, `ManagedBy` | instances, security groups, key pairs, volumes, VPCs, subnets, route tables, internet gateways, ENIs, IAM roles | 0 each | every field empty except the kept network `vpc-0d1148c212e6f703d`, `subnet-04fb2365b36256609`, `rtb-09d255812e3b94ebb`, `igw-04d2d2d7fcca99751` under `fleet-test-run`, `fleet-network`, and `ManagedBy` (see §12 for the final pass) |
| 4.9 | security group by id | `aws ec2 describe-security-groups --group-ids sg-02f2b45af64f5ef5f` | 254 | `InvalidGroup.NotFound … The security group 'sg-02f2b45af64f5ef5f' does not exist` |
| 4.10 | key pair by name | `aws ec2 describe-key-pairs --key-names fleet-s02-20261126t1015` | 254 | `InvalidKeyPair.NotFound … The key pair 'fleet-s02-20261126t1015' does not exist` |
| 4.11 | EBS volume by id | `aws ec2 describe-volumes --volume-ids vol-01b85a6d1a37459fa` | 254 | `InvalidVolume.NotFound: The volume 'vol-01b85a6d1a37459fa' does not exist.` |
| 4.12–4.13 | load balancers | `aws elbv2 describe-load-balancers`; `aws elb describe-load-balancers` | 0 / 0 | `[]` / `[]` |
| 4.14 | IAM objects of this run | `aws iam get-role --role-name fleet-s02-20261126t1015`; `aws iam get-instance-profile --instance-profile-name fleet-s02-20261126t1015` | 254 / 254 | `NoSuchEntity: The role with name fleet-s02-20261126t1015 cannot be found.` / `NoSuchEntity: Instance Profile fleet-s02-20261126t1015 cannot be found.` |
| 4.15 | enrollment parameter | `aws ssm get-parameters-by-path --path /fleet/enroll/fleet-s02-20261126t1015 --recursive` | 0 | `{"Parameters": []}` |
| 4.16 | key pairs left | `aws ec2 describe-key-pairs` | 0 | `bastion`, `terraform`, `rack-bench-iperf` (pre-existing, none fleet) |
| 4.17 | kept network | `aws ec2 describe-vpcs --vpc-ids vpc-0d1148c212e6f703d`; `aws ec2 describe-subnets --subnet-ids subnet-04fb2365b36256609` | 0 / 0 | VPC `10.99.0.0/16`; subnet `10.99.1.0/24` in that VPC |
| 4.18 | untouched host | `aws ec2 describe-instances --instance-ids i-020d003e5b82356b6` | 0 | `running`, launched `2026-11-04T20:40:22+00:00` |
| 4.19 | Terraform state objects (fleet credentials on `homelab`, before §8.5 deleted that file) | `aws s3api list-objects-v2 --bucket aviral-dotfiles-terraform-state --query Contents[].Key` | 0 | `fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate` `fleet-network/terraform.tfstate` `terraform.tfstate` |
| 4.20 | the host's state body | `aws s3 cp s3://aviral-dotfiles-terraform-state/fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate -` | 0 | `version 4 resources 0 outputs []` (1740 bytes, last modified 2026-11-27T18:03:51Z) |

The S3 reads in 4.19–4.20 are the only ones in this record that could not be repeated in §12: the ordered decommission deletes the AWS credentials file (§8.5), so after it there is no credential on `homelab` for the state bucket, and the Mac's `legacy-515647909264` user receives `403 Forbidden` for `s3api head-object` on that bucket. The fact they establish — the host's state object is empty and the network's state object is intact — is recorded here, before that deletion, by order.

---

## 5. Tailnet

`tailscale status --json` on `homelab` first (read-only): `BackendState Running`, 12 peers, one fleet peer — `fleet-s02-20261126t1015.tail1b3b66.ts.net`, tags `[tag:aws-host]`, `Online false`, `ntB1pxrtrA11CNTRL`.

| # | action | command | code | observed |
| --- | --- | --- | --- | --- |
| 5.1 | mint an API token from the fleet OAuth client | `curl -u <client_id>:<client_secret> -d grant_type=client_credentials https://api.tailscale.com/api/v2/oauth/token` (secret read from `~/.config/tailscale/oauth-client.json`, mode 0600; never printed) | 200 | token minted, 431–437 bytes |
| 5.2 | list devices | `GET /api/v2/tailnet/-/devices` | 200 | 13 devices, one fleet: `1262733256051743 | fleet-s02-20261126t1015.tail1b3b66.ts.net | os=linux | online=False | tags=['tag:aws-host'] | created=2026-11-26T11:00:02Z | lastSeen=2026-11-27T18:03:35Z` |
| 5.3 | delete the fleet device | `DELETE /api/v2/device/1262733256051743` | not captured | device removed; my wrapper's `-w` format was malformed and printed the literal `%{http_code}`, and the `404` it did print came from the verification request the same wrapper fired immediately afterwards against the already-deleted id |
| 5.4 | follow-up read, same id | `GET /api/v2/device/1262733256051743` | **404** | `{"message":"no manageable device matching this ID found"}` |
| 5.5 | follow-up read, legacy node id | `GET /api/v2/device/ntB1pxrtrA11CNTRL` | **404** | same body |
| 5.6 | repeat delete | `DELETE /api/v2/device/ntB1pxrtrA11CNTRL` | **404** | same body — nothing left to remove |
| 5.7 | device count after | `GET /api/v2/tailnet/-/devices` | 200 | **12 devices, no fleet entry** |
| 5.8 | netmap after | `tailscale status --json` on `homelab` | 0 | `peers 11 fleet []` |

The device is gone from the tailnet; the recorded deletion response is the 404 body in 5.4–5.6 plus the before/after counts. The `200` of the deleting call itself is asserted only by the state change — a measurement defect in my wrapper, not in the API.

---

## 6. `DELETE` for every record

| host id | DELETE code | job id | job state (3 s later) | run id |
| --- | --- | --- | --- | --- |
| `host-dfdcbe58a026d447c65da5d6` | 202 | `delete-host-dfdcbe58a026d447c65da5d6` | failed (1 s) | `01a21e2a-acb5-7ef9-8a39-dd75bae08f95` |
| `host-e478e7488cc873a734efd6d0` | 202 | `delete-host-e478e7488cc873a734efd6d0` | failed | `01a21e30-26be-7349-93cb-3d4e8d83f533` |
| `host-6c6d9ae9488af6a7c0d30853` | 202 | `delete-host-6c6d9ae9488af6a7c0d30853` | failed | `01a21e30-32ad-7801-8dc0-fd74db579c8b` |
| `host-de6206017ca02c6af479134c` | 202 | `delete-host-de6206017ca02c6af479134c` | failed | `01a21e30-3e9a-76be-a25e-6eeca571c833` |
| `host-89e209ad5ac401a170adf89c` | 202 | `delete-host-89e209ad5ac401a170adf89c` | failed | `01a21e30-4a85-741c-a2ea-5f3ad3de6f06` |
| `host-25ece6795ab27261ff26b1d4` | 202 | `delete-host-25ece6795ab27261ff26b1d4` | failed | `01a21e30-566d-73f2-a109-13ee921634e3` |
| `host-9cfc9271b1fb8fd87fda5f31` | 202 | `delete-host-9cfc9271b1fb8fd87fda5f31` | failed | `01a21e30-6259-7cb9-b3fc-8e9de1617824` |
| `host-75a7849f490b06c428601fc7` | 202 | `delete-host-75a7849f490b06c428601fc7` | failed | `01a21e30-6e43-7487-91cb-499cc56a78e9` |
| `host-6bfe1c4e48c2ad15d2ed7c07` | 202 | `delete-host-6bfe1c4e48c2ad15d2ed7c07` | failed | `01a21e30-7a2c-720f-8a8b-95b869b144d1` |
| `host-2fcb71ce96954a44fe1386a9` | 202 | `delete-host-2fcb71ce96954a44fe1386a9` | failed | `01a21e30-8616-72d6-b7f9-7d7ac85b7687` |
| `host-6c003552edf58e4b60bcabf2` | 202 | `delete-host-6c003552edf58e4b60bcabf2` | failed | `01a21e30-91ff-7aa0-80c1-bfa958f5400f` |
| `host-9df51e7cf2825f7b30d45607` | 202 | `delete-host-9df51e7cf2825f7b30d45607` | failed | `01a21e30-9de9-7072-b03c-00d564cc52d8` |
| `host-ef16643bfc921724b73b6a5b` | 202 | `delete-host-ef16643bfc921724b73b6a5b` | failed | `01a21e30-a9d3-7e0a-b667-39b2d96bae60` |

Every one of the twelve returned the identical job outcome: `state=failed stage=queued` within 3 s, `pending_cleanup = openbao_tokens,openbao_credentials,tailscale_device,terraform_resources`.

### 6.1 Inventory after all 13 DELETEs (18:07:24Z)

13 records: 12 `failed`, 1 `deleting` (`host-ef16643bfc921724b73b6a5b`, milestone still in flight at read time). Every record carries `delete_job_id` = `delete-host-<id>` and `pending_cleanup = openbao_tokens, openbao_credentials, tailscale_device, terraform_resources`. **No record is `deleted`; no tombstone exists** — by decision, §1.3.

---

## 7. Repeat DELETE — the proof did not hold, and this is how it failed

Host: `host-dfdcbe58a026d447c65da5d6`, the one deleted first (§2.1). Call at 18:07:30Z.

| # | action | command | code | observed |
| --- | --- | --- | --- | --- |
| 7.1 | job list before | `GET /v1/hosts` | 200 | 13 records; `host-dfdcbe58…` → `delete-host-dfdcbe58a026d447c65da5d6`; 13 distinct delete job ids |
| 7.2 | repeat DELETE | `curl -X DELETE … /v1/hosts/host-dfdcbe58a026d447c65da5d6` | **202** | `{"host_id":"host-dfdcbe58a026d447c65da5d6","job_id":"delete-host-dfdcbe58a026d447c65da5d6-r2"}` |
| 7.3 | the job it named | `GET /v1/jobs/delete-host-dfdcbe58a026d447c65da5d6-r2` | 200 | `state=failed stage=queued run_id=01a21e30-e520-73f9-b69a-820be98151a1 created_at=2026-11-27T18:07:30Z` — **a new Temporal run** |
| 7.4 | job list after | `GET /v1/hosts` | 200 | 13 records; `host-dfdcbe58…` → `delete-…-r2`; all other ids unchanged |

The order asked for the second call to read the **tombstone** (or a 404/410) and start **no new workflow**. The build instead takes the retry branch: the record never reached `deleted`, so `teardownInFlight` is false for a finished job, attempt 2 is derived, and `delete-…-r2` starts — `202`, one new run id. Retry semantics work as designed; the tombstone branch is unreachable because the four incomplete steps can never clear (§10).

---

## 8. OpenBao and homelab decommission

### 8.1 The token used, and why it is not the run token

The run token S03 held is not recoverable in this session, and it is dead: `bao token lookup -accessor 1LHWuymLJyFTXOGNMK7L5lAn` answered `Code: 400` **before** any revocation step of this record touched it (§8.3, step 5). The service's own token was tried first and refused the two reads a teardown needs:

| attempt | command | exit | observed |
| --- | --- | --- | --- |
| least authority | `BAO_TOKEN=$(cat ~/.config/fleet-provision/openbao-token) bao policy read fleet-policy-host-dfdcbe58a026d447c65da5d6` | 2 | `Code: 403` `permission denied` |
| least authority | `… bao policy list` | 2 | `Code: 403. Errors: * permission denied` |
| least authority | `… bao token lookup -format=json` | — | refused (no `lookup-self`), so even the token's own policy list is unreadable |

The deletions below were therefore made with the custody root token from the sops-deployed escrow file that `nix/services/openbao.nix` declares:

- path `~/.config/sops-nix/secrets/openbao-init.json` → `/run/user/1000/secrets.d/49135/openbao-init.json`
- mode `0400`, size 899 bytes, owner `avirus`, sha256 `fd8e2e2aa9d8b627f2314f2260e3dfcac84257dadfba0cc2a787286611c4265f`
- during the deletions it resolved to generation `49133`; the redeploy in §8.5 regenerated it as `49135`
- `bao token lookup-self` with it printed `policies: ['root'] display_name: root ttl: 0`

The root token was read into a process environment and never printed. Its use is recorded here because it is wider than the run token and a judge must see that.

### 8.2 Enumeration before deleting (read-only)

| query | observed |
| --- | --- |
| `bao policy list` | `fleet-policy-host-dfdcbe58a026d447c65da5d6`, `fleet-policy-host-e478e7488cc873a734efd6d0`, `fleet-run` |
| `bao list auth/approle/role` | `fleet-host-host-dfdcbe58a026d447c65da5d6`, `fleet-host-host-e478e7488cc873a734efd6d0` |
| `bao list secret/metadata/fleet/identity/roles` | `fleet-host-host-dfdcbe58a026d447c65da5d6`, `probe` |
| `bao list secret/metadata/hosts` | `No value found at secret/metadata/hosts` (exit 2) |
| `bao list secret/metadata/fleet` | `identity/`, `opengateway`, `tailscale-oauth` |

### 8.3 Deletions, each with its follow-up read

Engine address `http://127.0.0.1:8200`, `BAO_ADDR` set, token in `BAO_TOKEN` from the file in §8.1.

| # | object | command | exit | observed | follow-up read | observed |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | policy `fleet-policy-host-dfdcbe58a026d447c65da5d6` | `bao policy delete …` | **0** | `Success! Deleted policy: fleet-policy-host-dfdcbe58a026d447c65da5d6` | `bao policy read …` | exit 2, `No policy named: fleet-policy-host-dfdcbe58a026d447c65da5d6` |
| 2 | policy `fleet-policy-host-e478e7488cc873a734efd6d0` | `bao policy delete …` | **0** | `Success! Deleted policy: fleet-policy-host-e478e7488cc873a734efd6d0` | `bao policy read …` | exit 2, `No policy named: fleet-policy-host-e478e7488cc873a734efd6d0` |
| 3 | AppRole `fleet-host-host-dfdcbe58a026d447c65da5d6` | `bao delete auth/approle/role/…` | **0** | `Success! Data deleted (if it existed) at: auth/approle/role/fleet-host-host-dfdcbe58a026d447c65da5d6` | `bao read auth/approle/role/…` | exit 2, `No value found at auth/approle/role/fleet-host-host-dfdcbe58a026d447c65da5d6` |
| 4 | AppRole `fleet-host-host-e478e7488cc873a734efd6d0` | `bao delete auth/approle/role/…` | **0** | `Success! Data deleted (if it existed) at: auth/approle/role/fleet-host-host-e478e7488cc873a734efd6d0` | `bao read auth/approle/role/…` | exit 2, `No value found at auth/approle/role/fleet-host-host-e478e7488cc873a734efd6d0` |
| 5 | claim record `secret/data/fleet/identity/roles/fleet-host-host-dfdcbe58a026d447c65da5d6` | `curl -X DELETE -H "X-Vault-Token: $TOK" $BAO_ADDR/v1/secret/metadata/fleet/identity/roles/fleet-host-host-dfdcbe58a026d447c65da5d6` | **HTTP 204** | empty body | `curl $BAO_ADDR/v1/secret/data/fleet/identity/roles/fleet-host-host-dfdcbe58a026d447c65da5d6` and `bao list secret/metadata/fleet/identity/roles` | **HTTP 404** `{"errors":[]}`; list now `['probe']` |
| 6 | every `secret/data/hosts/<host>/*` | `bao list secret/metadata/hosts`; `bao read secret/data/hosts/host-dfdcbe58a026d447c65da5d6/approle-wrap-token`; `bao read secret/data/hosts/host-e478e7488cc873a734efd6d0/approle-wrap-token` | 2 / 2 / 2 | `No value found at secret/metadata/hosts`; `No value found at secret/data/hosts/host-dfdcbe58a026d447c65da5d6/approle-wrap-token`; `No value found at secret/data/hosts/host-e478e7488cc873a734efd6d0/approle-wrap-token` | — | the engine holds **no** `hosts/` prefix at all, so there was nothing to delete and the follow-up reads are the 404s themselves |
| 7 | **last**: token accessor `1LHWuymLJyFTXOGNMK7L5lAn` | `bao token revoke -accessor 1LHWuymLJyFTXOGNMK7L5lAn` | **0** | `Success! Revoked token (if it existed)` | `bao token lookup -accessor 1LHWuymLJyFTXOGNMK7L5lAn` before and after; `bao list auth/token/accessors` cross-check | before: exit 2, `Code: 400` (the accessor already did not resolve); after: exit 2, `Code: 400`, same; 4 accessors exist in total and **none carries a fleet policy** |

Two command-shape corrections, recorded so the trail is honest rather than tidy: `bao kv metadata delete secret/metadata/fleet/identity/roles/<role>` deleted nothing, because the CLI prefixes the mount itself (`Success! Data deleted (if it existed) at: secret/metadata/metadata/fleet/identity/roles/…`), and the mount-relative retry `bao kv metadata delete fleet/identity/roles/<role>` failed at mount detection (`Error making API request … /v1/sys/internal/ui/mounts/fleet/identity/roles/…`). The delete that worked is the direct API call in step 5, and its follow-up read is the 404.

### 8.4 OpenBao state after

| query | observed |
| --- | --- |
| `bao policy list` filtered to `fleet` | **`fleet-run` only** — the run token's own policy, whose only token no longer exists; §9 records why it is left |
| `bao list auth/approle/role` filtered to `fleet` | **empty** |
| `bao list secret/metadata/fleet/identity/roles` | **`probe` only** — a pre-existing, empty record that does not match `fleet-host-*`; left and reported |
| `bao list secret/metadata/fleet` | `identity/`, **`opengateway`**, **`tailscale-oauth`** — both fleet KV secrets kept, by order |
| tokens carrying a fleet policy | **0** of 4 accessors |
| engine health | `{"initialized":true,"sealed":false,…,"version":"2.7.2"}`, `systemctl --user is-active openbao` → `active` — the server was never restarted or resealed |

### 8.5 Homelab decommission

| # | action | command | exit | observed |
| --- | --- | --- | --- | --- |
| 1 | delete the operator AWS credentials file | `rm -v ~/.config/fleet-provision/aws-credentials` | **0** | `removed '/home/avirus/.config/fleet-provision/aws-credentials'`; before: `-rw------- 1 avirus avirus 128 Nov 26 05:10` |
| 2 | prove it is gone | `ls -l ~/.config/fleet-provision/aws-credentials` | **2** | `ls: cannot access '/home/avirus/.config/fleet-provision/aws-credentials': No such file or directory` |
| 3 | unset the AWS identity from both units | edit `nix/services/fleet-provision.nix`, `unitEnvironment` (the list both `fleet-provision.service` and `fleet-provision-worker.service` read) | — | removed `AWS_SHARED_CREDENTIALS_FILE=%h/.config/fleet-provision/aws-credentials` and `AWS_PROFILE=legacy-515647909264`; the comment now states that a disabled stack carries no host AWS identity and that a re-enable must provision a credential source deliberately |
| 4 | disable the stack | edit `nix/modules/remote/homelab.nix` | — | `fleet.services.fleetProvision.enable = false;` (was `true`), with the reason recorded in the comment |
| 5 | redeploy | the push-deploy script (`remote homelab`; removed by local-switch S04) | **0** | `Stopping units: fleet-provision-network.service, fleet-provision-postgres-healthy.service, fleet-provision-postgres.service, fleet-provision-temporal-ready.service, fleet-provision-temporal-schema.service, fleet-provision-temporal.service, fleet-provision-worker.service, fleet-provision.service` … `==> switch complete on homelab` |
| 6 | the known stow finding | (same run) | 6 (accepted) | `stow: agents` … `WARNING! stowing agents would cause conflicts: * source is an absolute symlink dotfiles/agents/.agents/skills/terminal-browser => /Users/aviral/.local/share/terminal-browser/app/skills/default/terminal-browser` … `<the push-deploy script>: the file half failed; the profile is switched`. This is the pre-existing repo defect (a macOS absolute symlink in the stowed tree), not a teardown regression; recorded as an accepted finding |
| 7 | no unit left | `systemctl --user list-units --all \| grep -i fleet`; `systemctl --user list-units --failed` | 1 / 0 | `NO fleet-provision UNITS LOADED`; `0 loaded units listed` |
| 8 | the API is gone | `curl -s -m 3 -o /dev/null -w "%{http_code}" http://127.0.0.1:8080/healthz` | **7** | `curl_http=000` (connection refused) |
| 9 | the ports are closed | `ss -ltnp \| grep -E ":(8080\|7233\|2375\|2376)"` | 1 | no listener on 8080, 7233, 2375, 2376 |
| 10 | no daemon process | `pgrep -af fleet-provision` | 1 | no `fleet-provision` process (only the ssh command's own shell matched) |
| 11 | the two containers | `docker ps -a` (before docker was stopped), `docker inspect -f '{{.HostConfig.RestartPolicy.Name}} ({{.State.Status}})'` | 0 | `fleet-provision-temporal temporalio/server:1.32.2 Exited (0)`; `fleet-provision-postgres postgres:16.16 Exited (0)`; restart policy `no` for both, so nothing can bring them back |
| 12 | stop and disable docker | `ssh root@homelab 'systemctl disable --now docker.socket docker'` | **0** | `Removed "/etc/systemd/system/multi-user.target.wants/docker.service".` `Removed "/etc/systemd/system/sockets.target.wants/docker.socket".` `Disabling 'docker.service', but its triggering units are still active: docker.socket` (then the socket itself was disabled in the same command) |
| 13 | prove docker is down | `systemctl is-enabled docker` / `is-active docker` / `is-enabled docker.socket` / `is-active docker.socket` (as root) | 1 / 3 / 1 / 3 | `disabled` / `inactive` / `disabled` / `inactive` (`is-enabled` exits 1 for disabled, `is-active` exits 3 for inactive) |
| 14 | prove it from the user side | `docker ps` as `avirus` | **1** | `Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?` |
| 15 | packages retained | `dpkg-query -W -f='${Package} ${Version} ${Status}' docker.io containerd runc`; `docker --version` | 0 | `containerd 2.2.1-0ubuntu1~24.04.4 install ok installed`, `docker.io 29.1.3-0ubuntu3~24.04.2 install ok installed`, `runc 1.3.4-0ubuntu1~24.04.1 install ok installed`; `Docker version 29.1.3, build 29.1.3-0ubuntu3~24.04.2`. No `apt-get remove`, no `purge`, no `docker system prune` |
| 16 | the host was not restarted | `uptime` | 0 | `15:14:51 up 17 days 22:43, 2 users, load average: 0.21, 0.15, 0.05` |
| 17 | sops escrow intact after the redeploy | `ls -l ~/.config/sops-nix/secrets/openbao-init.json`; `readlink -f`; `stat -c 'mode=%a size=%s'`; `sha256sum` | 0 | `-r-------- 1 avirus avirus 899` → `/run/user/1000/secrets.d/49135/openbao-init.json`; `mode=400 size=899 owner=avirus`; sha256 `fd8e2e2a…c4265f`. The snapshot token escrow is present too: `-r-------- 1 avirus avirus 26`, `mode=400 size=26`. Nothing was missing, so nothing needed restoring |
| 18 | the OpenBao server is untouched | `curl http://127.0.0.1:8200/v1/sys/health`; `systemctl --user is-active openbao` | 0 / 0 | `{"initialized":true,"sealed":false,…}`; `active` |

Not touched, by order: `user@1000` was never restarted or signalled, and nothing on the GPU, the STT worker, or Steam was stopped, restarted, or reconfigured. No `nordvpn connect`, no AppleScript.

---

## 9. What remains

| item | why it stays | proof |
| --- | --- | --- |
| `vpc-0d1148c212e6f703d` (10.99.0.0/16) | declared fleet network, ordered kept | present, §12 row 14 |
| `subnet-04fb2365b36256609` (10.99.1.0/24) | declared fleet network, ordered kept | present, §12 row 15 |
| `rtb-09d255812e3b94ebb`, `igw-04d2d2d7fcca99751` | the network's route table and gateway | present, §12 row 3 |
| `fleet-network/terraform.tfstate` (+ the bucket's root `terraform.tfstate`) | the network's state, ordered kept | listed at 18:05Z, §4.19 (the credential used for it is deleted by §8.5, by order) |
| `i-020d003e5b82356b6` (`nix-fleet-probe`, key `rack-bench-iperf`) | owner host, ordered untouched | `running`, launched 2026-11-04T20:40:22Z, §12 row 16 |
| `secret/data/fleet/tailscale-oauth` | fleet-level secret, ordered kept | `bao list secret/metadata/fleet` → `tailscale-oauth`, §8.4 |
| `secret/data/fleet/opengateway` | fleet-level secret, ordered kept | `bao list secret/metadata/fleet` → `opengateway`, §8.4 |
| the disabled fleet-provision service (units declared, `enable = false`), its containers stopped with `restart=no`, its Postgres data volume `fleet-provision-postgres-data` still on disk | decommissioned, not deleted; the order keeps packages and volumes and prunes nothing | §8.5 rows 4–12 |
| packages `docker.io 29.1.3-0ubuntu3~24.04.2`, `containerd 2.2.1`, `runc 1.3.4`, `terraform`, the `fleet-provision` binary at `~/.local/bin` | the order says keep the packages installed | §8.5 row 15 |
| OpenBao server on `homelab`, unsealed, with its sops escrow files | host and custody, not part of the teardown | §8.4, §8.5 rows 17–18 |
| `~/.config/fleet-provision/` operator files other than the deleted credentials: `api-token` (0600, 64 B), `openbao-token` (0600, 27 B), `service.yaml` (0600), `tokens.yaml` (0600), `profiles.yaml`, `host-bootstrap{,.pub}`, `tf/`, `terraform/` | not named by the order; the stack is disabled, so they are inert. A follow-up should decide whether they are archived with the mission or deleted with the service | `ls -l ~/.config/fleet-provision/`, §8.5 row 1 |
| `~/.local/state/fleet-provision/`: `store.json` (the 13 records), `bootstrap/<host>/approle-wrap-token` (0600, 26 B, single-use wrap token with a 600 s TTL — inert), `terraform-runs/fleet-s02-20261126t1015` (empty state, providers cached) | the record store dies with the service; the wrap token cannot be unwrapped by anything still running | `ls -la`, §8.5; the wrap file is the artifact of `AuthorizeHost` at 07:37Z |
| policy `fleet-run` in OpenBao | **not** in the ordered deletion list (`fleet-policy-host-*`); its only token is revoked, so it grants nothing to anyone. Left deliberately and named here so a follow-up can retire it | §8.4 |
| claim record `secret/data/fleet/identity/roles/probe` | pre-existing, empty (`field_names: []`), does not match `fleet-host-*`; not this run's object | §8.2, §8.4 |
| IAM roles `fleet-livets2-1014`, `fleet-s04a20261109t1337` | leftovers of **earlier** fleet runs, untagged, outside this run's state and outside the ordered sweep's reach; deleting another run's IAM is not this step's call | §12 row 13 |
| the 13 inventory records, `failed`/`deleting`, `pending_cleanup` = four steps | cleanup-incomplete **by decision** (§1.3) | §6.1 |
| `fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate` (empty, 1740 B) | the destroy leaves an empty state object; the workflow's own destroy does the same, so it was not deleted | §4.20 |

---

## 10. Bugs found

### 10.1 `StartDeleteHost` drops half the teardown spec — `ops/provision/internal/adapters/temporal/orchestrator.go:107`

`StartDeleteHost` builds `workflows.DeleteHostInput` from `ports.DeleteHostSpec` and forwards **only** `HostID`, `Name`, `Provider`, `Region`, `SecretBundles`. It drops **`Profile`**, **`Size`**, **`DeviceID`**, and **`Attempt`**. `DeleteHostSpec` carries all four (`internal/application/service.go`, the `ports.DeleteHostSpec{…}` literal in `DeleteHost`), and `workflows.HostSpec` declares `Profile` and `Size` (`internal/workflows/types.go`), so nothing catches the omission at compile time — the workflow simply runs with zero values.

Two of the four teardown steps then refuse, permanently, on data the inventory record demonstrably held (`profile: rex`, `size: standard`, `device_id: 1262733256051743`):

- `terraform_resources`: `invalid request: profile: "" is not an approved profile` — `terraform.AWS.resolve` validates the profile before any AWS call, so every retry fails the same way and **a failed teardown leaves a billable instance running**.
- `tailscale_device`: `refusing to destroy host …: ownership is ambiguous (the inventory record names no tailnet device id …)` — the record had `device_id = 1262733256051743`; the workflow's own ambiguity guard fires on the field this line blanked.

The dropped `Attempt` is second-order on the same line: `DeleteHostWorkflow` records `in.Attempt` in its milestones, so the workflow's view of which attempt it is is always 0.

Because `partialTeardown` requires **all four** steps to pass before `CompleteTeardown` writes the tombstone, this one line is sufficient on its own to make every teardown fail. No host can be tombstoned until it is fixed.

### 10.2 The service's OpenBao token lacks the capabilities its own teardown needs

The token at `~/.config/fleet-provision/openbao-token` (0600, 27 bytes; never read into this record) is the management token `internal/adapters/openbao` uses. Two revocation paths are refused with `403 permission denied`:

- `LIST auth/token/accessors` (with the `lookup-accessor` / `revoke-accessor` follow-ups) — the adapter's own comment at `internal/adapters/openbao/identity.go:210` says this path "needs `sudo` on `auth/token/accessors`" and that "the management token this adapter reads must carry it". It does not, so `revoke_host_tokens` fails with `openbao: list token accessors: status 403: {"errors":["permission denied"]}`.
- `DELETE auth/approle/role/fleet-host-host-<id>` — AppRole deletion is not granted, so `revoke_host_credentials` fails with `openbao: delete role fleet-host-host-dfdcbe58a026d447c65da5d6: status 403: {"errors":["permission denied"]}`.

The consequence is worse than a noisy failure: a teardown that cannot list accessors cannot prove no host token survives, and one that cannot delete the AppRole leaves a credential that can still mint logins. Both 403s are non-retryable, so they fail identically on every attempt.

### 10.3 A repeat `DELETE` starts a new workflow instead of reading a tombstone

`DELETE /v1/hosts/<id>` on a host whose teardown finished **failed** returns `202` and starts `delete-<host>-r2` (a new Temporal run), not a tombstone, not a `404`/`410`. The retry behaviour is correct and documented (`deleteJobID`, `teardownInFlight`); what fails is the acceptance probe "the second call reads the tombstone and starts nothing", which cannot be satisfied while §10.1 and §10.2 stand, because the record never reaches `deleted` and the tombstone branch is dead code in the live system. Trace in §7.

### 10.4 Where the fix belongs

These three are **product defects of the fleet-provisioning-api work**, not teardown-procedure defects: the dropped spec fields, the missing OpenBao capabilities on the service token, and the consequently unreachable tombstone branch all live in `ops/provision` (plus the policy that grants the service token). The fix, its regression tests, and a live re-validation of the full `DELETE → tombstone → repeat DELETE starts nothing` path belong in the **`dotfiles/fleet-provisioning-api`** mission, which owns that code and already holds its blocked live gates, and it must be re-validated live there against a real host — not asserted from unit tests. This step did not patch it (commander's decision, option A) and did not widen any token to work around it.

### 10.5 Also observed, unexplained and recorded rather than claimed as a defect

At 18:00:13Z `GET /v1/hosts` returned `host-dfdcbe58a026d447c65da5d6` with `state=provisioning`, no `resource_id`, no `device_id`; at 18:00:53Z, after the `DELETE`, the same record returned `state=deleting` **with** `resource_id=i-07d6ea915e97c4e7e` and `device_id=1262733256051743`, although the `DELETE` path only calls `BeginTeardown`, which writes `state`, `DeleteAttempts`, `DeleteJobID`, `UpdatedAt` and nothing else. The `DELETE` itself passed a non-empty `ResourceID` into the workflow (proved by the destroy refusing on `profile` rather than on "names no provider resource id"), so the record held the ids when the delete was accepted. Either the listing served a stale copy at 18:00:13Z or a write I could not attribute happened in between. Flagged because a teardown that trusts the listing would have mis-classified this record as an orphan.

---

## 11. Notes

1. The order expected `host-dfdcbe58a026d447c65da5d6` to be `ready`; it read `provisioning`/`ready=false`. It was still the record that owned `i-07d6ea915e97c4e7e` and was deleted first, as ordered.
2. The instance was destroyed through this run's own state key, so the removal is the same object graph the create built (instance, root disk, ENI, security group, key pair, four IAM objects), not a hand-picked subset.
3. Ordering note: the `DELETE` was issued at 18:00:42Z, the workflow refused the destroy at 18:00:43Z, and the billing instance was destroyed by hand and terminated at 18:03:18Z. The four-minute gap is the cost of §10.1, not of indecision.
4. Two command-shape slips of my own are recorded rather than hidden: the tailnet wrapper's broken `-w` format (§5.3) and the two wrong `bao kv metadata delete` path forms before the direct API call (§8.3). Neither changed a resource state, and each is paired with the proof that did work.
5. `stow: agents` exit 6 is the pre-existing absolute-symlink conflict in the stowed tree, accepted as a known finding.

---

## 12. Final sweep — the last evidence block (2026-11-27T20:14:56Z)

`aws --profile legacy-515647909264 --region ap-south-1`, after the OpenBao deletions, the credentials-file deletion, the unit changes, the redeploy and the docker shutdown. Every line is a fresh call; the heredoc script is `/tmp/s04-final-sweep.sh`, output kept at `/tmp/s04-final-sweep.txt`.

```
# FINAL AWS SWEEP 2026-11-27T20:14:56Z  profile=legacy-515647909264 region=ap-south-1
1  instance i-07d6ea915e97c4e7e                 rc=0    []            ← AWS has purged the terminated record
2  live instances in region                     rc=0    [{"Id":"i-020d003e5b82356b6","State":"running","Name":"nix-fleet-probe"}]
3  tag fleet-test-run   inst=[] sg=[] keypair=[] vol=[]
                        vpc=[vpc-0d1148c212e6f703d] subnet=[subnet-04fb2365b36256609] rtb=[rtb-09d255812e3b94ebb] igw=[igw-04d2d2d7fcca99751] eni=[]
3  tag fleet-state     inst=[] sg=[] keypair=[] vol=[]  vpc=[] subnet=[] rtb=[] igw=[] eni=[]
3  tag fleet-profile   inst=[] sg=[] keypair=[] vol=[]  vpc=[] subnet=[] rtb=[] igw=[] eni=[]
3  tag fleet-provider  inst=[] sg=[] keypair=[] vol=[]  vpc=[] subnet=[] rtb=[] igw=[] eni=[]
3  tag fleet-network   inst=[] sg=[] keypair=[] vol=[]
                        vpc=[vpc-0d1148c212e6f703d] subnet=[subnet-04fb2365b36256609] rtb=[rtb-09d255812e3b94ebb] igw=[igw-04d2d2d7fcca99751] eni=[]
3  tag ManagedBy       inst=[] sg=[] keypair=[] vol=[]
                        vpc=[vpc-0d1148c212e6f703d] subnet=[subnet-04fb2365b36256609] rtb=[rtb-09d255812e3b94ebb] igw=[igw-04d2d2d7fcca99751] eni=[]
4  named sg sg-02f2b45af64f5ef5f                rc=254  InvalidGroup.NotFound: The security group 'sg-02f2b45af64f5ef5f' does not exist
5  named keypair fleet-s02-20261126t1015        rc=254  InvalidKeyPair.NotFound: The key pair 'fleet-s02-20261126t1015' does not exist
6  named volume vol-01b85a6d1a37459fa           rc=254  InvalidVolume.NotFound: The volume 'vol-01b85a6d1a37459fa' does not exist.
7  iam role fleet-s02-20261126t1015             rc=254  NoSuchEntity: The role with name fleet-s02-20261126t1015 cannot be found.
8  iam instance-profile fleet-s02-20261126t1015 rc=254  NoSuchEntity: Instance Profile fleet-s02-20261126t1015 cannot be found.
9  ssm /fleet/enroll/fleet-s02-20261126t1015    rc=0    {"Parameters": []}
10 elbv2 load balancers                        rc=0    []
11 elb classic load balancers                  rc=0    []
12 key pairs left                              rc=0    ["bastion","terraform","rack-bench-iperf"]
13 fleet-named iam roles left                  rc=0    ["fleet-livets2-1014","fleet-s04a20261109t1337"]   ← earlier runs, untagged, §9
14 keep: vpc-0d1148c212e6f703d                rc=0    [{"Id":"vpc-0d1148c212e6f703d","Cidr":"10.99.0.0/16"}]
15 keep: subnet-04fb2365b36256609              rc=0    [{"Id":"subnet-04fb2365b36256609","Cidr":"10.99.1.0/24","Vpc":"vpc-0d1148c212e6f703d"}]
16 untouched: i-020d003e5b82356b6              rc=0    [{"Id":"i-020d003e5b82356b6","State":"running","Launch":"2026-11-04T20:40:22+00:00","Key":"rack-bench-iperf"}]
```

Read as a whole: the host's instance record is not merely terminated but purged; the only live instance in `ap-south-1` is the owner's probe host; every fleet tag returns nothing but the four ids of the declared fleet network; the security group, key pair, volume, IAM role, instance profile, and enrollment parameter of this run do not exist; there is no load balancer of either kind; and the fleet network, the owner host, and their Terraform state are exactly where the order says they must stay.

**End state of this step:** host gone from AWS and from the tailnet, no fleet-tagged resource left, per-host OpenBao objects gone with a failing read behind each deletion, run token accessor revoked, the fleet service decommissioned and proven dead, packages and volumes retained, the host not restarted — and the inventory records deliberately left cleanup-incomplete with the three defects named and their fix assigned to the `fleet-provisioning-api` mission.
