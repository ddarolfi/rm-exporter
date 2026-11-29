export namespace backend {
	
	export class SSHConfig {
	    host: string;
	    port: number;
	    user: string;
	    password: string;
	    keyPath: string;
	    passphrase: string;
	    apiPort: number;
	    strictHostKey: boolean;
	    knownHostsPath: string;
	    enableWebInterface: boolean;
	    connectTimeoutSeconds: number;
	
	    static createFrom(source: any = {}) {
	        return new SSHConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.password = source["password"];
	        this.keyPath = source["keyPath"];
	        this.passphrase = source["passphrase"];
	        this.apiPort = source["apiPort"];
	        this.strictHostKey = source["strictHostKey"];
	        this.knownHostsPath = source["knownHostsPath"];
	        this.enableWebInterface = source["enableWebInterface"];
	        this.connectTimeoutSeconds = source["connectTimeoutSeconds"];
	    }
	}
	export class ConnectionConfig {
	    mode: string;
	    address: string;
	    ssh: SSHConfig;
	
	    static createFrom(source: any = {}) {
	        return new ConnectionConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.address = source["address"];
	        this.ssh = this.convertValues(source["ssh"], SSHConfig);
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
	export class DocInfo {
	    Id: string;
	    ParentId: string;
	    IsFolder: boolean;
	    Name: string;
	    Bookmarked: boolean;
	    // Go type: time
	    LastModified?: any;
	    FileType?: string;
	    DisplayPath?: string;
	    TabletPath: string[];
	
	    static createFrom(source: any = {}) {
	        return new DocInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Id = source["Id"];
	        this.ParentId = source["ParentId"];
	        this.IsFolder = source["IsFolder"];
	        this.Name = source["Name"];
	        this.Bookmarked = source["Bookmarked"];
	        this.LastModified = this.convertValues(source["LastModified"], null);
	        this.FileType = source["FileType"];
	        this.DisplayPath = source["DisplayPath"];
	        this.TabletPath = source["TabletPath"];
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
	export class RmExportOptions {
	    Pdf: boolean;
	    Rmdoc: boolean;
	    Location: string;
	    PreserveDirStruct: boolean;
	    TimeoutSeconds: number;
	
	    static createFrom(source: any = {}) {
	        return new RmExportOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Pdf = source["Pdf"];
	        this.Rmdoc = source["Rmdoc"];
	        this.Location = source["Location"];
	        this.PreserveDirStruct = source["PreserveDirStruct"];
	        this.TimeoutSeconds = source["TimeoutSeconds"];
	    }
	}
	
	export class SelectionInfo {
	    Id: string;
	    Status: number;
	
	    static createFrom(source: any = {}) {
	        return new SelectionInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Id = source["Id"];
	        this.Status = source["Status"];
	    }
	}

}

