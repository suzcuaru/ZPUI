export namespace app {
	
	export class StartupLogger {
	
	
	    static createFrom(source: any = {}) {
	        return new StartupLogger(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}

}

export namespace tray {
	
	export class DashSeries {
	    id: string;
	    points: number[];
	    pct: number;
	    ok: number;
	    total: number;
	
	    static createFrom(source: any = {}) {
	        return new DashSeries(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.points = source["points"];
	        this.pct = source["pct"];
	        this.ok = source["ok"];
	        this.total = source["total"];
	    }
	}
	export class DashService {
	    on: boolean;
	    detail: string;
	
	    static createFrom(source: any = {}) {
	        return new DashService(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.on = source["on"];
	        this.detail = source["detail"];
	    }
	}
	export class Dashboard {
	    series: DashSeries[];
	    engine: DashService;
	    dns: DashService;
	    socks: DashService;
	    tg: DashService;
	
	    static createFrom(source: any = {}) {
	        return new Dashboard(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.series = this.convertValues(source["series"], DashSeries);
	        this.engine = this.convertValues(source["engine"], DashService);
	        this.dns = this.convertValues(source["dns"], DashService);
	        this.socks = this.convertValues(source["socks"], DashService);
	        this.tg = this.convertValues(source["tg"], DashService);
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
	export class Strategy {
	    Name: string;
	    Filename: string;
	    Current: boolean;
	    Score: number;
	    HasScore: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Strategy(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Filename = source["Filename"];
	        this.Current = source["Current"];
	        this.Score = source["Score"];
	        this.HasScore = source["HasScore"];
	    }
	}

}

