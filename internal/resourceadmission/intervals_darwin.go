//go:build darwin && cgo

package resourceadmission

/*
#include <libproc.h>
#include <sys/proc_info.h>
#include <sys/resource.h>
#include <mach/mach_time.h>
#include <unistd.h>
#include <string.h>
typedef struct {int node; int compiler; int pid; uint64_t birth; double seconds;} cpu_point;
static int group_cpu(int group, cpu_point *out) {
 int ids[257];
 mach_timebase_info_data_t tb;
 if(group<=0 || getpgid(group)!=group || mach_timebase_info(&tb)!=0 || !tb.denom) return 0;
 int bytes=proc_listpids(PROC_PGRP_ONLY,group,ids,sizeof(ids));
 if(bytes<=0 || bytes>=sizeof(ids))return 0;
 int count=0,leader=0;
 for(int i=0;i<bytes/sizeof(int);i++) {
  int pid=ids[i];
  struct rusage_info_v0 info;
  if(pid<=0 || getpgid(pid)!=group || proc_pid_rusage(pid,RUSAGE_INFO_V0,(rusage_info_t *)&info)!=0 || getpgid(pid)!=group) return 0;
  if(pid==group) leader=1;
  char path[PROC_PIDPATHINFO_MAXSIZE]={0};
  if(proc_pidpath(pid,path,sizeof(path))>0) {
   const char *base=strrchr(path,'/');
   out[count].node=base && strcmp(base,"/node")==0;
   out[count].compiler=base && strcmp(base,"/compile")==0 && strstr(path,"/pkg/tool/darwin_")!=NULL;
  }
  out[count].pid=pid;
  out[count].birth=info.ri_proc_start_abstime;
  out[count].seconds=((double)info.ri_user_time+info.ri_system_time)*tb.numer/tb.denom/1e9;
  count++;
 }
 return leader?count:0;
}
// Follow only a PID advertised by this step. Reject stale, inaccessible
// or unrelated processes and stop after a bounded number of parents.
static int marked_child(int pid, int root, uint64_t birth) {
 struct proc_bsdinfo b;
 struct rusage_info_v0 first, last, parent;
 char path[PROC_PIDPATHINFO_MAXSIZE]={0};
 if(pid<=1 || root<=1 || proc_pid_rusage(pid,RUSAGE_INFO_V0,(rusage_info_t *)&first)!=0 ||
    proc_pidpath(pid,path,sizeof(path))<=0) return 0;
 const char *base=strrchr(path,'/');
 if(!base || strcmp(base,"/node")!=0) return 0;
 int current=pid;
 uint64_t child=first.ri_proc_start_abstime;
 for(int depth=0;depth<32 && current>1;depth++) {
  if(current==root) {
   return child==birth && proc_pid_rusage(pid,RUSAGE_INFO_V0,(rusage_info_t *)&last)==0 &&
          last.ri_proc_start_abstime==first.ri_proc_start_abstime;
  }
  if(proc_pidinfo(current,PROC_PIDTBSDINFO,0,&b,sizeof(b))!=sizeof(b) ||
     b.pbi_ppid<=1 || proc_pid_rusage(b.pbi_ppid,RUSAGE_INFO_V0,(rusage_info_t *)&parent)!=0 ||
     parent.ri_proc_start_abstime>child) return 0;
  child=parent.ri_proc_start_abstime;
  current=b.pbi_ppid;
 }
 return 0;
}
*/
import "C"

const intervalSupported = true

func groupCPU(pgid int, nodes *[]processKey) (map[processKey]float64, int) {
	var data [257]C.cpu_point
	n := int(C.group_cpu(C.int(pgid), &data[0]))
	if n == 0 {
		return nil, 0
	}
	values := make(map[processKey]float64, n)
	compilers := 0
	for _, p := range data[:n] {
		compilers += int(p.compiler)
		id := processKey{int(p.pid), uint64(p.birth)}
		if p.node != 0 {
			*nodes = append(*nodes, id)
		}
		values[id] = float64(p.seconds)
	}
	return values, compilers
}

func markedChild(pid int, root processKey) bool {
	return C.marked_child(C.int(pid), C.int(root.pid), C.uint64_t(root.birth)) != 0
}
