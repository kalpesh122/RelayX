#!/usr/bin/env python3
"""
RelayX Backend Health Dashboard
Real-time monitoring of all infrastructure components
"""

import subprocess
import psutil
import time
import json
import os
from datetime import datetime
from typing import Dict, List, Any, Optional

class RelayXHealthDashboard:
    def __init__(self):
        self.last_check = None
        self.services = {
            'database': {'port': 5432, 'name': 'PostgreSQL'},
            'redis': {'port': 6379, 'name': 'Redis'},
            'comp_api': {'port': 8080, 'name': 'ComplianceHub API'},
            'rev_api': {'port': 8081, 'name': 'RevenueGrid API'},
            'trace_api': {'port': 8082, 'name': 'TraceGraph API'},
            'contract_api': {'port': 8083, 'name': 'ContractGuard API'},
            'trustmesh_api': {'port': 8084, 'name': 'TrustMesh API'}
        }
    
    def check_port(self, port: int) -> bool:
        """Check if a port is listening"""
        for conn in psutil.net_connections():
            if conn.laddr.port == port and conn.status == 'LISTEN':
                return True
        return False
    
    def check_database(self) -> Dict[str, Any]:
        """Check PostgreSQL database health"""
        result = {
            'status': 'unknown',
            'version': None,
            'databases': [],
            'connections': 0,
            'size': None,
            'error': None
        }
        
        try:
            # Check if port is listening
            if not self.check_port(5432):
                result['status'] = 'down'
                result['error'] = 'Port 5432 not listening'
                return result
            
            # Test connection and get version
            cmd = ['psql', 'postgres://localhost:5432/postgres', '-t', '-c', 'SELECT version();']
            version_result = subprocess.run(cmd, capture_output=True, text=True, timeout=5)
            
            if version_result.returncode == 0:
                result['version'] = version_result.stdout.strip()
                result['status'] = 'healthy'
                
                # Get database list
                cmd = ['psql', 'postgres://localhost:5432/postgres', '-t', '-c', '\\l']
                db_result = subprocess.run(cmd, capture_output=True, text=True, timeout=5)
                if db_result.returncode == 0:
                    # Parse database names (simplified)
                    lines = db_result.stdout.split('\n')
                    result['databases'] = [line.split('|')[0].strip() for line in lines if '|' in line and not line.strip().startswith('-')]
                
                # Get connection count
                cmd = ['psql', 'postgres://localhost:5432/postgres', '-t', '-c', 'SELECT count(*) FROM pg_stat_activity;']
                conn_result = subprocess.run(cmd, capture_output=True, text=True, timeout=5)
                if conn_result.returncode == 0:
                    result['connections'] = int(conn_result.stdout.strip())
                
            else:
                result['status'] = 'error'
                result['error'] = version_result.stderr.strip()
                
        except subprocess.TimeoutExpired:
            result['status'] = 'timeout'
            result['error'] = 'Database query timeout'
        except Exception as e:
            result['status'] = 'error'
            result['error'] = str(e)
        
        return result
    
    def check_redis(self) -> Dict[str, Any]:
        """Check Redis cache health"""
        result = {
            'status': 'unknown',
            'version': None,
            'memory_usage': None,
            'connected_clients': 0,
            'error': None
        }
        
        try:
            # Check if port is listening
            if not self.check_port(6379):
                result['status'] = 'down'
                result['error'] = 'Port 6379 not listening'
                return result
            
            # Test connection
            ping_result = subprocess.run(['redis-cli', 'ping'], capture_output=True, text=True, timeout=5)
            
            if ping_result.returncode == 0 and ping_result.stdout.strip() == 'PONG':
                result['status'] = 'healthy'
                
                # Get Redis info
                info_result = subprocess.run(['redis-cli', 'info', 'server'], capture_output=True, text=True, timeout=5)
                if info_result.returncode == 0:
                    for line in info_result.stdout.split('\n'):
                        if line.startswith('redis_version:'):
                            result['version'] = line.split(':')[1].strip()
                
                # Get memory info
                memory_result = subprocess.run(['redis-cli', 'info', 'memory'], capture_output=True, text=True, timeout=5)
                if memory_result.returncode == 0:
                    for line in memory_result.stdout.split('\n'):
                        if line.startswith('used_memory_human:'):
                            result['memory_usage'] = line.split(':')[1].strip()
                
                # Get clients info
                clients_result = subprocess.run(['redis-cli', 'info', 'clients'], capture_output=True, text=True, timeout=5)
                if clients_result.returncode == 0:
                    for line in clients_result.stdout.split('\n'):
                        if line.startswith('connected_clients:'):
                            result['connected_clients'] = int(line.split(':')[1].strip())
            else:
                result['status'] = 'error'
                result['error'] = ping_result.stderr.strip() or 'Failed to ping Redis'
                
        except subprocess.TimeoutExpired:
            result['status'] = 'timeout'
            result['error'] = 'Redis query timeout'
        except Exception as e:
            result['status'] = 'error'
            result['error'] = str(e)
        
        return result
    
    def check_service_endpoint(self, port: int, endpoint: str = '/health') -> Dict[str, Any]:
        """Check HTTP service endpoint"""
        result = {
            'status': 'unknown',
            'response_time': None,
            'status_code': None,
            'response': None,
            'error': None
        }
        
        try:
            import urllib.request
            import urllib.error
            import time
            
            # Check if port is listening first
            if not self.check_port(port):
                result['status'] = 'down'
                result['error'] = f'Port {port} not listening'
                return result
            
            url = f'http://localhost:{port}{endpoint}'
            start_time = time.time()
            
            try:
                with urllib.request.urlopen(url, timeout=5) as response:
                    result['response_time'] = round((time.time() - start_time) * 1000, 2)
                    result['status_code'] = response.getcode()
                    result['response'] = response.read().decode('utf-8')[:200]  # Limit response size
                    
                    if result['status_code'] == 200:
                        result['status'] = 'healthy'
                    else:
                        result['status'] = 'unhealthy'
                        
            except urllib.error.HTTPError as e:
                result['status'] = 'error'
                result['status_code'] = e.code
                result['error'] = f'HTTP {e.code}: {e.reason}'
            except urllib.error.URLError as e:
                result['status'] = 'error'
                result['error'] = f'Connection error: {e.reason}'
                
        except Exception as e:
            result['status'] = 'error'
            result['error'] = str(e)
        
        return result
    
    def get_system_metrics(self) -> Dict[str, Any]:
        """Get system resource metrics"""
        try:
            # CPU usage
            cpu_percent = psutil.cpu_percent(interval=1)
            
            # Memory usage
            memory = psutil.virtual_memory()
            
            # Disk usage
            disk = psutil.disk_usage('/')
            
            # Network stats
            network = psutil.net_io_counters()
            
            # Process count
            process_count = len(psutil.pids())
            
            return {
                'cpu': {
                    'percent': cpu_percent,
                    'count': psutil.cpu_count()
                },
                'memory': {
                    'total': memory.total,
                    'available': memory.available,
                    'percent': memory.percent,
                    'used': memory.used
                },
                'disk': {
                    'total': disk.total,
                    'used': disk.used,
                    'free': disk.free,
                    'percent': round((disk.used / disk.total) * 100, 2)
                },
                'network': {
                    'bytes_sent': network.bytes_sent,
                    'bytes_recv': network.bytes_recv,
                    'packets_sent': network.packets_sent,
                    'packets_recv': network.packets_recv
                },
                'processes': process_count
            }
        except Exception as e:
            return {'error': str(e)}
    
    def format_bytes(self, bytes_value: int) -> str:
        """Format bytes to human readable format"""
        for unit in ['B', 'KB', 'MB', 'GB', 'TB']:
            if bytes_value < 1024.0:
                return f"{bytes_value:.1f}{unit}"
            bytes_value /= 1024.0
        return f"{bytes_value:.1f}PB"
    
    def run_health_check(self) -> Dict[str, Any]:
        """Run comprehensive health check"""
        self.last_check = datetime.now()
        
        health_status = {
            'timestamp': self.last_check.isoformat(),
            'database': self.check_database(),
            'redis': self.check_redis(),
            'services': {},
            'system': self.get_system_metrics()
        }
        
        # Check service endpoints
        for service_key, service_info in self.services.items():
            if service_key not in ['database', 'redis']:  # Skip infrastructure services
                health_status['services'][service_key] = self.check_service_endpoint(service_info['port'])
        
        return health_status
    
    def print_dashboard(self, health_status: Dict[str, Any]):
        """Print formatted health dashboard"""
        print("\n" + "="*60)
        print("🏥 RelayX Backend Health Dashboard")
        print("="*60)
        print(f"Last Check: {health_status['timestamp']}")
        print()
        
        # Infrastructure status
        print("🗄️  Infrastructure Status")
        print("-" * 30)
        
        # Database
        db = health_status['database']
        status_icon = "✅" if db['status'] == 'healthy' else "❌" if db['status'] in ['down', 'error'] else "⚠️"
        print(f"{status_icon} PostgreSQL: {db['status'].upper()}")
        if db['version']:
            print(f"   Version: {db['version'][:50]}...")
        if db['databases']:
            print(f"   Databases: {len(db['databases'])} ({', '.join(db['databases'][:3])}{'...' if len(db['databases']) > 3 else ''})")
        if db['connections']:
            print(f"   Active Connections: {db['connections']}")
        if db['error']:
            print(f"   Error: {db['error']}")
        
        # Redis
        redis = health_status['redis']
        status_icon = "✅" if redis['status'] == 'healthy' else "❌" if redis['status'] in ['down', 'error'] else "⚠️"
        print(f"{status_icon} Redis: {redis['status'].upper()}")
        if redis['version']:
            print(f"   Version: {redis['version']}")
        if redis['memory_usage']:
            print(f"   Memory Usage: {redis['memory_usage']}")
        if redis['connected_clients']:
            print(f"   Connected Clients: {redis['connected_clients']}")
        if redis['error']:
            print(f"   Error: {redis['error']}")
        
        print()
        
        # Services status
        print("🌐 Services Status")
        print("-" * 30)
        
        for service_key, service_result in health_status['services'].items():
            service_name = self.services[service_key]['name']
            port = self.services[service_key]['port']
            
            status_icon = "✅" if service_result['status'] == 'healthy' else "❌" if service_result['status'] in ['down', 'error'] else "⚠️"
            print(f"{status_icon} {service_name} (:{port}): {service_result['status'].upper()}")
            
            if service_result['response_time']:
                print(f"   Response Time: {service_result['response_time']}ms")
            if service_result['status_code']:
                print(f"   HTTP Status: {service_result['status_code']}")
            if service_result['error']:
                print(f"   Error: {service_result['error']}")
        
        print()
        
        # System metrics
        print("💾 System Resources")
        print("-" * 30)
        
        system = health_status['system']
        if 'error' not in system:
            # CPU
            cpu_icon = "🟢" if system['cpu']['percent'] < 70 else "🟡" if system['cpu']['percent'] < 90 else "🔴"
            print(f"{cpu_icon} CPU Usage: {system['cpu']['percent']:.1f}% ({system['cpu']['count']} cores)")
            
            # Memory
            memory_icon = "🟢" if system['memory']['percent'] < 70 else "🟡" if system['memory']['percent'] < 90 else "🔴"
            memory_used = self.format_bytes(system['memory']['used'])
            memory_total = self.format_bytes(system['memory']['total'])
            print(f"{memory_icon} Memory Usage: {system['memory']['percent']:.1f}% ({memory_used}/{memory_total})")
            
            # Disk
            disk_icon = "🟢" if system['disk']['percent'] < 70 else "🟡" if system['disk']['percent'] < 90 else "🔴"
            disk_used = self.format_bytes(system['disk']['used'])
            disk_total = self.format_bytes(system['disk']['total'])
            print(f"{disk_icon} Disk Usage: {system['disk']['percent']:.1f}% ({disk_used}/{disk_total})")
            
            # Network
            network_sent = self.format_bytes(system['network']['bytes_sent'])
            network_recv = self.format_bytes(system['network']['bytes_recv'])
            print(f"🌐 Network: {network_sent} sent, {network_recv} received")
            
            # Processes
            print(f"⚙️  Active Processes: {system['processes']}")
        else:
            print(f"❌ System metrics error: {system['error']}")
        
        print("\n" + "="*60)
        
        # Overall health score
        total_checks = 0
        healthy_checks = 0
        
        if health_status['database']['status'] == 'healthy':
            healthy_checks += 1
        total_checks += 1
        
        if health_status['redis']['status'] == 'healthy':
            healthy_checks += 1
        total_checks += 1
        
        for service_result in health_status['services'].values():
            if service_result['status'] == 'healthy':
                healthy_checks += 1
            total_checks += 1
        
        health_score = (healthy_checks / total_checks) * 100 if total_checks > 0 else 0
        
        score_icon = "🟢" if health_score >= 90 else "🟡" if health_score >= 70 else "🔴"
        print(f"{score_icon} Overall Health Score: {health_score:.1f}% ({healthy_checks}/{total_checks})")
        print()
    
    def save_health_report(self, health_status: Dict[str, Any], filename: str = "health_report.json"):
        """Save health status to JSON file"""
        try:
            with open(filename, 'w') as f:
                json.dump(health_status, f, indent=2, default=str)
            print(f"📁 Health report saved to: {filename}")
        except Exception as e:
            print(f"❌ Failed to save health report: {e}")
    
    def monitor_continuously(self, interval: int = 30):
        """Monitor health continuously"""
        print("🔄 Starting continuous health monitoring...")
        print(f"⏱️  Check interval: {interval} seconds")
        print("Press Ctrl+C to stop")
        
        try:
            while True:
                health_status = self.run_health_check()
                
                # Clear screen (works on most terminals)
                os.system('clear' if os.name == 'posix' else 'cls')
                
                self.print_dashboard(health_status)
                
                time.sleep(interval)
                
        except KeyboardInterrupt:
            print("\n👋 Monitoring stopped by user")

def main():
    """Main execution function"""
    import argparse
    
    parser = argparse.ArgumentParser(description='RelayX Backend Health Dashboard')
    parser.add_argument('--monitor', '-m', action='store_true', help='Continuous monitoring mode')
    parser.add_argument('--interval', '-i', type=int, default=30, help='Monitor interval in seconds (default: 30)')
    parser.add_argument('--save', '-s', type=str, help='Save report to JSON file')
    parser.add_argument('--json', action='store_true', help='Output as JSON')
    
    args = parser.parse_args()
    
    dashboard = RelayXHealthDashboard()
    
    if args.monitor:
        dashboard.monitor_continuously(args.interval)
    else:
        health_status = dashboard.run_health_check()
        
        if args.json:
            print(json.dumps(health_status, indent=2, default=str))
        else:
            dashboard.print_dashboard(health_status)
        
        if args.save:
            dashboard.save_health_report(health_status, args.save)

if __name__ == "__main__":
    main()