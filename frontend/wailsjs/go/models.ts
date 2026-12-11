export namespace api {
	
	export class ClientActivity {
	    key_name: string;
	    key_id: string;
	    source: string;
	    remote: string;
	    requests: number;
	    errors: number;
	    // Go type: time
	    last_seen: any;
	
	    static createFrom(source: any = {}) {
	        return new ClientActivity(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key_name = source["key_name"];
	        this.key_id = source["key_id"];
	        this.source = source["source"];
	        this.remote = source["remote"];
	        this.requests = source["requests"];
	        this.errors = source["errors"];
	        this.last_seen = this.convertValues(source["last_seen"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Config {
	    enabled: boolean;
	    listen_address: string;
	    port: number;
	    tls_cert_file: string;
	    tls_key_file: string;
	    allowed_cidrs: string[];
	    disable_confirmation: boolean;
	    rate_limit_per_minute: number;
	    max_concurrent_jobs: number;
	    max_body_bytes: number;
	    job_retention_days: number;
	    job_retention_max: number;
	    result_max_bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.listen_address = source["listen_address"];
	        this.port = source["port"];
	        this.tls_cert_file = source["tls_cert_file"];
	        this.tls_key_file = source["tls_key_file"];
	        this.allowed_cidrs = source["allowed_cidrs"];
	        this.disable_confirmation = source["disable_confirmation"];
	        this.rate_limit_per_minute = source["rate_limit_per_minute"];
	        this.max_concurrent_jobs = source["max_concurrent_jobs"];
	        this.max_body_bytes = source["max_body_bytes"];
	        this.job_retention_days = source["job_retention_days"];
	        this.job_retention_max = source["job_retention_max"];
	        this.result_max_bytes = source["result_max_bytes"];
	    }
	}
	export class Confirmation {
	    token: string;
	    key_id: string;
	    key_name: string;
	    operation: string;
	    status: string;
	    summary?: number[];
	    decided_by?: string;
	    // Go type: time
	    decided_at?: any;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    expires_at: any;
	
	    static createFrom(source: any = {}) {
	        return new Confirmation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.token = source["token"];
	        this.key_id = source["key_id"];
	        this.key_name = source["key_name"];
	        this.operation = source["operation"];
	        this.status = source["status"];
	        this.summary = source["summary"];
	        this.decided_by = source["decided_by"];
	        this.decided_at = this.convertValues(source["decided_at"], null);
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.expires_at = this.convertValues(source["expires_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CreateKeyRequest {
	    name: string;
	    scopes: string[];
	    allowed_group_ids: string[];
	    expires_in_days: number;
	    require_approval: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CreateKeyRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.scopes = source["scopes"];
	        this.allowed_group_ids = source["allowed_group_ids"];
	        this.expires_in_days = source["expires_in_days"];
	        this.require_approval = source["require_approval"];
	    }
	}
	export class KeyView {
	    id: string;
	    name: string;
	    prefix: string;
	    scopes: string[];
	    allowed_group_ids: string[];
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    expires_at?: any;
	    // Go type: time
	    revoked_at?: any;
	    // Go type: time
	    last_used_at?: any;
	    last_used_ip: string;
	    active: boolean;
	    require_approval: boolean;
	
	    static createFrom(source: any = {}) {
	        return new KeyView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.prefix = source["prefix"];
	        this.scopes = source["scopes"];
	        this.allowed_group_ids = source["allowed_group_ids"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.expires_at = this.convertValues(source["expires_at"], null);
	        this.revoked_at = this.convertValues(source["revoked_at"], null);
	        this.last_used_at = this.convertValues(source["last_used_at"], null);
	        this.last_used_ip = source["last_used_ip"];
	        this.active = source["active"];
	        this.require_approval = source["require_approval"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CreatedKey {
	    key: string;
	    info: KeyView;
	
	    static createFrom(source: any = {}) {
	        return new CreatedKey(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.info = this.convertValues(source["info"], KeyView);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Status {
	    running: boolean;
	    enabled: boolean;
	    address: string;
	    base_url: string;
	    docs_url: string;
	    openapi_url: string;
	    mcp_url: string;
	    tls: boolean;
	    loopback: boolean;
	    // Go type: time
	    started_at?: any;
	    last_error: string;
	    in_flight: number;
	    sse_clients: number;
	    jobs: Record<string, number>;
	    total_requests: number;
	    operations: number;
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.enabled = source["enabled"];
	        this.address = source["address"];
	        this.base_url = source["base_url"];
	        this.docs_url = source["docs_url"];
	        this.openapi_url = source["openapi_url"];
	        this.mcp_url = source["mcp_url"];
	        this.tls = source["tls"];
	        this.loopback = source["loopback"];
	        this.started_at = this.convertValues(source["started_at"], null);
	        this.last_error = source["last_error"];
	        this.in_flight = source["in_flight"];
	        this.sse_clients = source["sse_clients"];
	        this.jobs = source["jobs"];
	        this.total_requests = source["total_requests"];
	        this.operations = source["operations"];
	        this.version = source["version"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class EngineStatus {
	    version: string;
	    engine: Record<string, any>;
	    api: Status;
	    jobs: Record<string, number>;
	    pending_approvals: number;
	    clients: ClientActivity[];
	    goroutines: number;
	    memory_mb: number;
	
	    static createFrom(source: any = {}) {
	        return new EngineStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.engine = source["engine"];
	        this.api = this.convertValues(source["api"], Status);
	        this.jobs = source["jobs"];
	        this.pending_approvals = source["pending_approvals"];
	        this.clients = this.convertValues(source["clients"], ClientActivity);
	        this.goroutines = source["goroutines"];
	        this.memory_mb = source["memory_mb"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Error {
	    code: string;
	    message: string;
	    details?: any;
	
	    static createFrom(source: any = {}) {
	        return new Error(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.message = source["message"];
	        this.details = source["details"];
	    }
	}
	export class JobLinks {
	    self: string;
	    events: string;
	    cancel: string;
	
	    static createFrom(source: any = {}) {
	        return new JobLinks(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.self = source["self"];
	        this.events = source["events"];
	        this.cancel = source["cancel"];
	    }
	}
	export class JobView {
	    id: string;
	    operation: string;
	    status: string;
	    percent: number;
	    message?: string;
	    done?: number;
	    total?: number;
	    key_id?: string;
	    key_name?: string;
	    source?: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    started_at?: any;
	    // Go type: time
	    finished_at?: any;
	    event_count: number;
	    result?: any;
	    result_truncated?: boolean;
	    persisted?: boolean;
	    error?: Error;
	    links: JobLinks;
	
	    static createFrom(source: any = {}) {
	        return new JobView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.operation = source["operation"];
	        this.status = source["status"];
	        this.percent = source["percent"];
	        this.message = source["message"];
	        this.done = source["done"];
	        this.total = source["total"];
	        this.key_id = source["key_id"];
	        this.key_name = source["key_name"];
	        this.source = source["source"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.started_at = this.convertValues(source["started_at"], null);
	        this.finished_at = this.convertValues(source["finished_at"], null);
	        this.event_count = source["event_count"];
	        this.result = source["result"];
	        this.result_truncated = source["result_truncated"];
	        this.persisted = source["persisted"];
	        this.error = this.convertValues(source["error"], Error);
	        this.links = this.convertValues(source["links"], JobLinks);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class RequestLog {
	    // Go type: time
	    time: any;
	    request_id: string;
	    method: string;
	    path: string;
	    operation: string;
	    status: number;
	    duration_ms: number;
	    key_id: string;
	    key_name: string;
	    remote: string;
	    source: string;
	    dry_run?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RequestLog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.time = this.convertValues(source["time"], null);
	        this.request_id = source["request_id"];
	        this.method = source["method"];
	        this.path = source["path"];
	        this.operation = source["operation"];
	        this.status = source["status"];
	        this.duration_ms = source["duration_ms"];
	        this.key_id = source["key_id"];
	        this.key_name = source["key_name"];
	        this.remote = source["remote"];
	        this.source = source["source"];
	        this.dry_run = source["dry_run"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ScopeInfo {
	    scope: string;
	    description: string;
	
	    static createFrom(source: any = {}) {
	        return new ScopeInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.scope = source["scope"];
	        this.description = source["description"];
	    }
	}

}

export namespace audit {
	
	export class AuditReport {
	    device_id: string;
	    device_ip: string;
	    device_hostname: string;
	    status: string;
	    error_message: string;
	    backup_id: string;
	    backup_status: string;
	    // Go type: time
	    backup_at?: any;
	    total_rules: number;
	    passed: number;
	    failed: number;
	    compliant: number;
	    non_compliant: number;
	    not_applicable: number;
	    indeterminate: number;
	    errors: number;
	    assessed: number;
	    score: number;
	    results: models.AuditResult[];
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new AuditReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.device_id = source["device_id"];
	        this.device_ip = source["device_ip"];
	        this.device_hostname = source["device_hostname"];
	        this.status = source["status"];
	        this.error_message = source["error_message"];
	        this.backup_id = source["backup_id"];
	        this.backup_status = source["backup_status"];
	        this.backup_at = this.convertValues(source["backup_at"], null);
	        this.total_rules = source["total_rules"];
	        this.passed = source["passed"];
	        this.failed = source["failed"];
	        this.compliant = source["compliant"];
	        this.non_compliant = source["non_compliant"];
	        this.not_applicable = source["not_applicable"];
	        this.indeterminate = source["indeterminate"];
	        this.errors = source["errors"];
	        this.assessed = source["assessed"];
	        this.score = source["score"];
	        this.results = this.convertValues(source["results"], models.AuditResult);
	        this.created_at = this.convertValues(source["created_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace diff {
	
	export class DiffLine {
	    type: string;
	    content: string;
	    line_a: number;
	    line_b: number;
	
	    static createFrom(source: any = {}) {
	        return new DiffLine(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.content = source["content"];
	        this.line_a = source["line_a"];
	        this.line_b = source["line_b"];
	    }
	}
	export class DiffResult {
	    diffs: DiffLine[];
	    added: number;
	    removed: number;
	    unchanged: number;
	    summary: string;
	
	    static createFrom(source: any = {}) {
	        return new DiffResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.diffs = this.convertValues(source["diffs"], DiffLine);
	        this.added = source["added"];
	        this.removed = source["removed"];
	        this.unchanged = source["unchanged"];
	        this.summary = source["summary"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace enginelock {
	
	export class Info {
	    pid: number;
	    mode: string;
	    version: string;
	    // Go type: time
	    started_at: any;
	    api_url?: string;
	
	    static createFrom(source: any = {}) {
	        return new Info(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pid = source["pid"];
	        this.mode = source["mode"];
	        this.version = source["version"];
	        this.started_at = this.convertValues(source["started_at"], null);
	        this.api_url = source["api_url"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace main {
	
	export class APIOverview {
	    status: api.Status;
	    config: api.Config;
	
	    static createFrom(source: any = {}) {
	        return new APIOverview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = this.convertValues(source["status"], api.Status);
	        this.config = this.convertValues(source["config"], api.Config);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class APIScopeCatalog {
	    scopes: api.ScopeInfo[];
	    presets: Record<string, Array<string>>;
	
	    static createFrom(source: any = {}) {
	        return new APIScopeCatalog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.scopes = this.convertValues(source["scopes"], api.ScopeInfo);
	        this.presets = source["presets"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AppSettings {
	    theme: string;
	    language: string;
	    backup_dir: string;
	    max_workers: number;
	    log_retention_days: number;
	    ephemeral_inventory: boolean;
	    ssh_host_key_policy: string;
	    allowed_networks: string[];
	
	    static createFrom(source: any = {}) {
	        return new AppSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.theme = source["theme"];
	        this.language = source["language"];
	        this.backup_dir = source["backup_dir"];
	        this.max_workers = source["max_workers"];
	        this.log_retention_days = source["log_retention_days"];
	        this.ephemeral_inventory = source["ephemeral_inventory"];
	        this.ssh_host_key_policy = source["ssh_host_key_policy"];
	        this.allowed_networks = source["allowed_networks"];
	    }
	}
	export class AuditLogQuery {
	    limit: number;
	    offset: number;
	    action: string;
	
	    static createFrom(source: any = {}) {
	        return new AuditLogQuery(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.limit = source["limit"];
	        this.offset = source["offset"];
	        this.action = source["action"];
	    }
	}
	export class BackupRequest {
	    device_ids: string[];
	    config_type: string;
	    credential_id: string;
	    username: string;
	    password: string;
	    ip_list: string[];
	
	    static createFrom(source: any = {}) {
	        return new BackupRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.device_ids = source["device_ids"];
	        this.config_type = source["config_type"];
	        this.credential_id = source["credential_id"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.ip_list = source["ip_list"];
	    }
	}
	export class CredentialInput {
	    id: string;
	    name: string;
	    username: string;
	    password: string;
	    private_key: string;
	    snmp_community: string;
	    snmp_auth_key: string;
	    snmp_priv_key: string;
	    snmp_version: string;
	    snmp_auth_protocol: string;
	    snmp_priv_protocol: string;
	    snmp_username: string;
	
	    static createFrom(source: any = {}) {
	        return new CredentialInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.private_key = source["private_key"];
	        this.snmp_community = source["snmp_community"];
	        this.snmp_auth_key = source["snmp_auth_key"];
	        this.snmp_priv_key = source["snmp_priv_key"];
	        this.snmp_version = source["snmp_version"];
	        this.snmp_auth_protocol = source["snmp_auth_protocol"];
	        this.snmp_priv_protocol = source["snmp_priv_protocol"];
	        this.snmp_username = source["snmp_username"];
	    }
	}
	export class DiffRequest {
	    text_a: string;
	    text_b: string;
	    ignore_patterns: string[];
	    ignore_case: boolean;
	    ignore_whitespace: boolean;
	    trim_trailing: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DiffRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text_a = source["text_a"];
	        this.text_b = source["text_b"];
	        this.ignore_patterns = source["ignore_patterns"];
	        this.ignore_case = source["ignore_case"];
	        this.ignore_whitespace = source["ignore_whitespace"];
	        this.trim_trailing = source["trim_trailing"];
	    }
	}
	export class EngineConnection {
	    mode: string;
	    state: string;
	    url: string;
	    holder?: enginelock.Info;
	    engine_mode?: string;
	    engine_version?: string;
	    key_name?: string;
	    message?: string;
	    can_use_local: boolean;
	    detected?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new EngineConnection(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.state = source["state"];
	        this.url = source["url"];
	        this.holder = this.convertValues(source["holder"], enginelock.Info);
	        this.engine_mode = source["engine_mode"];
	        this.engine_version = source["engine_version"];
	        this.key_name = source["key_name"];
	        this.message = source["message"];
	        this.can_use_local = source["can_use_local"];
	        this.detected = source["detected"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PlaybookRunRequest {
	    playbook_id: string;
	    device_ids: string[];
	    credential_id: string;
	
	    static createFrom(source: any = {}) {
	        return new PlaybookRunRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.playbook_id = source["playbook_id"];
	        this.device_ids = source["device_ids"];
	        this.credential_id = source["credential_id"];
	    }
	}
	export class SNMPTestResult {
	    ip: string;
	    reachable: boolean;
	    data: Record<string, string>;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new SNMPTestResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ip = source["ip"];
	        this.reachable = source["reachable"];
	        this.data = source["data"];
	        this.error = source["error"];
	    }
	}
	export class SSHCommandRequest {
	    device_ids: string[];
	    commands: string[];
	
	    static createFrom(source: any = {}) {
	        return new SSHCommandRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.device_ids = source["device_ids"];
	        this.commands = source["commands"];
	    }
	}
	export class SSHHostKeyView {
	    endpoint: string;
	    key_type: string;
	    fingerprint: string;
	    status: string;
	    pending_type?: string;
	    pending_fingerprint?: string;
	    // Go type: time
	    first_seen_at: any;
	    // Go type: time
	    last_seen_at: any;
	
	    static createFrom(source: any = {}) {
	        return new SSHHostKeyView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.endpoint = source["endpoint"];
	        this.key_type = source["key_type"];
	        this.fingerprint = source["fingerprint"];
	        this.status = source["status"];
	        this.pending_type = source["pending_type"];
	        this.pending_fingerprint = source["pending_fingerprint"];
	        this.first_seen_at = this.convertValues(source["first_seen_at"], null);
	        this.last_seen_at = this.convertValues(source["last_seen_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ScanRequest {
	    cidr: string;
	    ip_list: string[];
	    community: string;
	    credential_id: string;
	    workers: number;
	    timeout_sec: number;
	
	    static createFrom(source: any = {}) {
	        return new ScanRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cidr = source["cidr"];
	        this.ip_list = source["ip_list"];
	        this.community = source["community"];
	        this.credential_id = source["credential_id"];
	        this.workers = source["workers"];
	        this.timeout_sec = source["timeout_sec"];
	    }
	}
	export class SelfTestCheck {
	    name: string;
	    ok: boolean;
	    level: string;
	    detail: string;
	
	    static createFrom(source: any = {}) {
	        return new SelfTestCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.ok = source["ok"];
	        this.level = source["level"];
	        this.detail = source["detail"];
	    }
	}

}

export namespace models {
	
	export class AuditLog {
	    id: string;
	    action: string;
	    entity_type: string;
	    entity_id: string;
	    details: string;
	    status: string;
	    duration_ms: number;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new AuditLog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.action = source["action"];
	        this.entity_type = source["entity_type"];
	        this.entity_id = source["entity_id"];
	        this.details = source["details"];
	        this.status = source["status"];
	        this.duration_ms = source["duration_ms"];
	        this.created_at = this.convertValues(source["created_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AuditResult {
	    id: string;
	    device_id: string;
	    rule_id: string;
	    rule_name: string;
	    passed: boolean;
	    status: string;
	    category: string;
	    expected: string;
	    risk: string;
	    details: string;
	    evidence: string;
	    severity: string;
	    remediation: string;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new AuditResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.device_id = source["device_id"];
	        this.rule_id = source["rule_id"];
	        this.rule_name = source["rule_name"];
	        this.passed = source["passed"];
	        this.status = source["status"];
	        this.category = source["category"];
	        this.expected = source["expected"];
	        this.risk = source["risk"];
	        this.details = source["details"];
	        this.evidence = source["evidence"];
	        this.severity = source["severity"];
	        this.remediation = source["remediation"];
	        this.created_at = this.convertValues(source["created_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AuditRule {
	    id: string;
	    name: string;
	    description: string;
	    category: string;
	    risk: string;
	    pattern: string;
	    must_match: boolean;
	    vendor: string;
	    severity: string;
	    remediation: string;
	    enabled: boolean;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new AuditRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.category = source["category"];
	        this.risk = source["risk"];
	        this.pattern = source["pattern"];
	        this.must_match = source["must_match"];
	        this.vendor = source["vendor"];
	        this.severity = source["severity"];
	        this.remediation = source["remediation"];
	        this.enabled = source["enabled"];
	        this.created_at = this.convertValues(source["created_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Backup {
	    id: string;
	    device_id: string;
	    config_type: string;
	    file_path: string;
	    file_size_bytes: number;
	    sha256_hash: string;
	    status: string;
	    duration_ms: number;
	    error_message: string;
	    content?: string;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new Backup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.device_id = source["device_id"];
	        this.config_type = source["config_type"];
	        this.file_path = source["file_path"];
	        this.file_size_bytes = source["file_size_bytes"];
	        this.sha256_hash = source["sha256_hash"];
	        this.status = source["status"];
	        this.duration_ms = source["duration_ms"];
	        this.error_message = source["error_message"];
	        this.content = source["content"];
	        this.created_at = this.convertValues(source["created_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CredentialView {
	    id: string;
	    name: string;
	    username: string;
	    has_password: boolean;
	    has_private_key: boolean;
	    has_snmp_community: boolean;
	    snmp_version: string;
	    snmp_auth_protocol: string;
	    snmp_priv_protocol: string;
	    snmp_username: string;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new CredentialView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.username = source["username"];
	        this.has_password = source["has_password"];
	        this.has_private_key = source["has_private_key"];
	        this.has_snmp_community = source["has_snmp_community"];
	        this.snmp_version = source["snmp_version"];
	        this.snmp_auth_protocol = source["snmp_auth_protocol"];
	        this.snmp_priv_protocol = source["snmp_priv_protocol"];
	        this.snmp_username = source["snmp_username"];
	        this.created_at = this.convertValues(source["created_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Device {
	    id: string;
	    ip: string;
	    hostname: string;
	    vendor: string;
	    model: string;
	    os_version: string;
	    location: string;
	    contact: string;
	    uptime_seconds: number;
	    mac_address: string;
	    serial_number: string;
	    tags: string;
	    snmp_version: string;
	    snmp_port: number;
	    ssh_port: number;
	    credential_id: string;
	    description: string;
	    group_id: string;
	    group_name: string;
	    // Go type: time
	    last_seen_at?: any;
	    // Go type: time
	    last_connectivity_check_at?: any;
	    connectivity_status: string;
	    host_key_policy: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;
	
	    static createFrom(source: any = {}) {
	        return new Device(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.ip = source["ip"];
	        this.hostname = source["hostname"];
	        this.vendor = source["vendor"];
	        this.model = source["model"];
	        this.os_version = source["os_version"];
	        this.location = source["location"];
	        this.contact = source["contact"];
	        this.uptime_seconds = source["uptime_seconds"];
	        this.mac_address = source["mac_address"];
	        this.serial_number = source["serial_number"];
	        this.tags = source["tags"];
	        this.snmp_version = source["snmp_version"];
	        this.snmp_port = source["snmp_port"];
	        this.ssh_port = source["ssh_port"];
	        this.credential_id = source["credential_id"];
	        this.description = source["description"];
	        this.group_id = source["group_id"];
	        this.group_name = source["group_name"];
	        this.last_seen_at = this.convertValues(source["last_seen_at"], null);
	        this.last_connectivity_check_at = this.convertValues(source["last_connectivity_check_at"], null);
	        this.connectivity_status = source["connectivity_status"];
	        this.host_key_policy = source["host_key_policy"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DeviceGroup {
	    id: string;
	    name: string;
	    description: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;
	
	    static createFrom(source: any = {}) {
	        return new DeviceGroup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Playbook {
	    id: string;
	    name: string;
	    description: string;
	    content: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;
	
	    static createFrom(source: any = {}) {
	        return new Playbook(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.content = source["content"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ScheduledJob {
	    id: string;
	    name: string;
	    job_type: string;
	    cron_expression: string;
	    payload: string;
	    enabled: boolean;
	    // Go type: time
	    last_run_at?: any;
	    last_status: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;
	
	    static createFrom(source: any = {}) {
	        return new ScheduledJob(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.job_type = source["job_type"];
	        this.cron_expression = source["cron_expression"];
	        this.payload = source["payload"];
	        this.enabled = source["enabled"];
	        this.last_run_at = this.convertValues(source["last_run_at"], null);
	        this.last_status = source["last_status"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace playbook {
	
	export class StepResult {
	    name: string;
	    command: string;
	    output: string;
	    passed: boolean;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new StepResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.command = source["command"];
	        this.output = source["output"];
	        this.passed = source["passed"];
	        this.error = source["error"];
	    }
	}
	export class ExecutionResult {
	    DeviceID: string;
	    DeviceIP: string;
	    Steps: StepResult[];
	    Status: string;
	    TotalMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ExecutionResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.DeviceID = source["DeviceID"];
	        this.DeviceIP = source["DeviceIP"];
	        this.Steps = this.convertValues(source["Steps"], StepResult);
	        this.Status = source["Status"];
	        this.TotalMs = source["TotalMs"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace ssh {
	
	export class Result {
	    DeviceID: string;
	    IP: string;
	    Outputs: Record<string, string>;
	    Error: any;
	    Duration: number;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.DeviceID = source["DeviceID"];
	        this.IP = source["IP"];
	        this.Outputs = source["Outputs"];
	        this.Error = source["Error"];
	        this.Duration = source["Duration"];
	    }
	}

}

