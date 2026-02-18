import { useState, useEffect } from 'react';

export default function Duplicates() {
  const [scanStatus, setScanStatus] = useState({ status: 'idle' });
  const [groups, setGroups] = useState([]);
  const [filterPath, setFilterPath] = useState('');
  const [selectedFiles, setSelectedFiles] = useState(new Set());
  const [previewData, setPreviewData] = useState(null);
  const [lightboxUrl, setLightboxUrl] = useState(null);

  const fetchStatus = async () => {
    try {
      const res = await fetch('/api/scan/status');
      const data = await res.json();
      setScanStatus(data);
      // 如果当前是 hashing (analyzing) 阶段完成，自动刷新结果
      if (data.status === 'done') {
        if (data.current_stage === 'analyzing_deep' || data.current_stage === 'hashing_deep') {
            fetchDuplicates('deep');
        } else {
            fetchDuplicates();
        }
      }
    } catch (e) {
      console.error(e);
    }
  };

  const fetchDuplicates = async (mode = '') => {
    try {
      const url = mode === 'deep' ? '/api/duplicates?mode=deep' : '/api/duplicates';
      const res = await fetch(url);
      const data = await res.json();
      setGroups(data.groups || []);
    } catch (e) {
      console.error(e);
    }
  };

  useEffect(() => {
    fetchStatus();
    fetchDuplicates(); // 初始加载普通结果
    const interval = setInterval(() => {
      // 仅当正在分析时轮询
      fetchStatus();
    }, 2000);
    return () => clearInterval(interval);
  }, []);

  const handleAnalyze = async () => {
    await fetch('/api/scan/analyze', { method: 'POST' });
    setScanStatus({ ...scanStatus, status: 'running', current_stage: 'analyzing' });
  };

  const handleAnalyzeDeep = async () => {
    if (!window.confirm("Deep Scan will ignore EXIF data for JPG/PNG files to find duplicates.\n\nNote: HEIC/MOV/MP4 are currently only supported via exact match (MD5) due to format complexity. Continue?")) {
        return;
    }
    await fetch('/api/scan/analyze-deep', { method: 'POST' });
    setScanStatus({ ...scanStatus, status: 'running', current_stage: 'analyzing_deep' });
  };

  const selectMatchingFiles = () => {
    if (!filterPath) return;
    const next = new Set(selectedFiles);
    
    // Iterate all groups, find matching files
    groups.forEach(group => {
      const matching = group.files.filter(f => f.path.toLowerCase().includes(filterPath.toLowerCase()));
      
      if (matching.length === 0) return;

      if (matching.length === group.files.length) {
        // If all files in group match filter, keep the first one unselected to be safe
        matching.slice(1).forEach(f => next.add(f.id));
      } else {
        // If some files don't match, they will be kept, so we can select all matching ones
        matching.forEach(f => next.add(f.id));
      }
    });
    setSelectedFiles(next);
  };

  const toggleFile = (id) => {
    const next = new Set(selectedFiles);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setSelectedFiles(next);
  };

  const handlePreviewCleanup = async () => {
    // 检查是否有组被全选
    const fullySelectedGroups = groups.filter(group => {
      const selectedCount = group.files.filter(f => selectedFiles.has(f.id)).length;
      return selectedCount > 0 && selectedCount === group.files.length;
    });

    if (fullySelectedGroups.length > 0) {
      alert(`Safety Check Failed: You are trying to delete ALL copies in ${fullySelectedGroups.length} group(s). Please keep at least one copy per group.`);
      return;
    }

    const res = await fetch('/api/cleanup/preview', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ delete_ids: Array.from(selectedFiles) }),
    });
    const data = await res.json();
    setPreviewData(data);
  };

  const handleExecuteCleanup = async () => {
    const res = await fetch('/api/cleanup/execute', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ delete_ids: Array.from(selectedFiles) }),
    });
    const data = await res.json();
    alert(`Deleted ${data.deleted_count} files, freed ${formatSize(data.freed_space)}`);
    setPreviewData(null);
    setSelectedFiles(new Set());
    fetchDuplicates();
  };

  const formatSize = (bytes) => {
    if (bytes === 0) return '0 B';
    const k = 1024;
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB'];
    const i = Math.floor(Math.log(bytes) / Math.log(k));
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i];
  };

  const getFileExt = (filename) => {
    return filename.split('.').pop().toLowerCase();
  };

  const isImage = (ext) => ['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp'].includes(ext);
  const isVideo = (ext) => ['mp4', 'webm', 'mov', 'avi'].includes(ext);

  const filteredGroups = groups.filter(group => {
    if (!filterPath) return true;
    return group.files.some(file => file.path.toLowerCase().includes(filterPath.toLowerCase()));
  });

  return (
    <div>
      <div className="flex justify-between items-center mb-6">
        <div>
          <h2 className="text-2xl font-bold text-gray-800">Duplicate Files</h2>
          <div className="text-gray-500 text-sm mt-1">
            <div className="flex items-center gap-2">
              <span>Status:</span>
              <span className={`font-semibold px-2 py-0.5 rounded text-xs uppercase tracking-wide ${
                scanStatus.status === 'running' ? 'bg-blue-100 text-blue-800' : 
                scanStatus.status === 'done' ? 'bg-green-100 text-green-800' : 
                'bg-gray-100 text-gray-800'
              }`}>
                {scanStatus.status}
              </span>
              {scanStatus.duration && (
                 <span className="text-xs text-gray-400">• Duration: {scanStatus.duration}</span>
              )}
            </div>
            
            {scanStatus.status === 'running' && (
              <div className="mt-2 space-y-1">
                <div className="flex items-center gap-2 text-xs">
                   <span className="font-medium text-gray-700 w-20">Scanning:</span>
                   <span>{scanStatus.total_files || 0} files found ({formatSize(scanStatus.scanned_size || 0)})</span>
                </div>
                {scanStatus.current_stage === 'hashing' && scanStatus.hash_total > 0 && (
                   <div className="flex items-center gap-2 text-xs w-full max-w-md">
                     <span className="font-medium text-gray-700 w-20">Hashing:</span>
                     <div className="flex-1 bg-gray-200 rounded-full h-2 overflow-hidden">
                       <div 
                         className="bg-blue-500 h-full transition-all duration-500" 
                         style={{ width: `${(scanStatus.processed / scanStatus.hash_total) * 100}%` }}
                       ></div>
                     </div>
                     <span className="w-12 text-right">{Math.round((scanStatus.processed / scanStatus.hash_total) * 100)}%</span>
                   </div>
                )}
                <div className="text-xs text-gray-400 truncate max-w-lg font-mono" title={scanStatus.current_path}>
                  {scanStatus.current_path}
                </div>
              </div>
            )}
          </div>
        </div>
        <div className="flex gap-3">
            <button 
            onClick={() => fetchDuplicates()} 
            className="px-4 py-2 bg-gray-100 text-gray-600 rounded-lg hover:bg-gray-200 transition font-medium"
            >
            Refresh
            </button>
            <button 
            onClick={handleAnalyze} 
            disabled={scanStatus.status === 'running'}
            className={`px-6 py-2 rounded-lg font-medium text-white shadow-sm transition ${
                scanStatus.status === 'running' ? 'bg-gray-400 cursor-not-allowed' : 'bg-green-600 hover:bg-green-700'
            }`}
            >
            {scanStatus.status === 'running' && scanStatus.current_stage !== 'analyzing_deep' ? 'Analyzing...' : 'Quick Find'}
            </button>
            
            <button 
            onClick={handleAnalyzeDeep} 
            disabled={scanStatus.status === 'running'}
            className={`px-6 py-2 rounded-lg font-medium text-white shadow-sm transition ${
                scanStatus.status === 'running' ? 'bg-gray-400 cursor-not-allowed' : 'bg-purple-600 hover:bg-purple-700'
            }`}
            >
            {scanStatus.status === 'running' && (scanStatus.current_stage === 'analyzing_deep' || scanStatus.current_stage === 'hashing_deep') ? 'Deep Scanning...' : 'Deep Find (Ignore EXIF)'}
            </button>
        </div>
      </div>

      {groups.length === 0 && scanStatus.status !== 'running' && (
        <div className="text-center py-12 bg-gray-50 rounded-lg border border-dashed border-gray-300">
          <p className="text-gray-500 text-lg mb-2">No duplicates found yet.</p>
          <p className="text-gray-400 text-sm">
            1. Go to <strong>Folders</strong> tab and scan your directories.<br/>
            2. Click <strong>Find Duplicates</strong> above to analyze results.
          </p>
        </div>
      )}

      {groups.length > 0 && (
        <div className="mb-6 flex gap-4 bg-white p-4 rounded-lg shadow-sm border border-gray-200 items-center">
          <div className="flex-1">
            <input
              type="text"
              placeholder="Filter by path (e.g. /backup/photos)"
              value={filterPath}
              onChange={(e) => setFilterPath(e.target.value)}
              className="w-full px-4 py-2 border rounded-lg focus:ring-2 focus:ring-blue-500 focus:outline-none"
            />
          </div>
          {filterPath && (
            <button
              onClick={selectMatchingFiles}
              className="px-4 py-2 bg-blue-50 text-blue-600 rounded-lg hover:bg-blue-100 font-medium whitespace-nowrap"
            >
              Select Matches
            </button>
          )}
        </div>
      )}

      {filteredGroups.map((group) => (
        <div key={group.md5} className="mb-6 bg-white border border-gray-200 rounded-lg shadow-sm overflow-hidden">
          <div className="bg-gray-50 px-4 py-3 border-b border-gray-200 flex justify-between items-center">
            <div className="flex items-center gap-2">
                <span className="font-mono text-xs text-gray-500 bg-gray-200 px-2 py-1 rounded select-all">{group.md5}</span>
            </div>
            <span className="font-medium text-gray-700 bg-white border px-2 py-1 rounded text-sm shadow-sm">
                {formatSize(group.size)} × {group.count} files = <span className="text-red-600">{formatSize(group.size * (group.count - 1))} wasted</span>
            </span>
          </div>
          <ul className="divide-y divide-gray-100">
            {group.files.map(file => (
              <li key={file.id} className={`flex items-center p-4 hover:bg-blue-50 transition group ${selectedFiles.has(file.id) ? 'bg-red-50' : ''}`}>
                <div className="flex items-center h-5">
                    <input 
                    type="checkbox" 
                    checked={selectedFiles.has(file.id)} 
                    onChange={() => toggleFile(file.id)}
                    className="h-5 w-5 text-red-600 focus:ring-red-500 border-gray-300 rounded cursor-pointer"
                    />
                </div>
                <div className="ml-4 flex-1 min-w-0 cursor-pointer" onClick={() => toggleFile(file.id)}>
                  <p className="text-sm font-medium text-gray-900 truncate">
                    {file.filename}
                  </p>
                  <p className="text-xs text-gray-500 truncate font-mono" title={file.path}>
                    {filterPath ? (
                      file.path.split(new RegExp(`(${filterPath})`, 'gi')).map((part, i) => 
                        part.toLowerCase() === filterPath.toLowerCase() ? <span key={i} className="bg-yellow-200 text-black">{part}</span> : part
                      )
                    ) : file.path}
                  </p>
                  <div className="flex items-center gap-4 mt-1">
                    <p className="text-xs text-gray-400">Modified: {new Date(file.modified_at).toLocaleString()}</p>
                    <p className="text-xs text-gray-400">ID: {file.id}</p>
                  </div>
                </div>
                <div className="ml-4">
                  {isImage(getFileExt(file.filename)) && (
                    <img 
                      src={`/api/files/${file.id}/preview`} 
                      alt="preview" 
                      className="h-16 w-16 object-cover rounded border bg-gray-100 cursor-zoom-in hover:opacity-90 transition"
                      onClick={(e) => {
                        e.stopPropagation(); // 阻止触发 toggleFile
                        setLightboxUrl(`/api/files/${file.id}/preview`);
                      }}
                    />
                  )}
                  {isVideo(getFileExt(file.filename)) && (
                    <video src={`/api/files/${file.id}/preview`} className="h-16 w-16 object-cover rounded border bg-gray-100" />
                  )}
                </div>
              </li>
            ))}
          </ul>
        </div>
      ))}

      {selectedFiles.size > 0 && (
        <div className="fixed bottom-6 right-6 flex gap-4 animate-bounce-in">
          <button 
            onClick={handlePreviewCleanup}
            className="bg-gray-900 text-white px-6 py-3 rounded-full shadow-xl hover:bg-black transition font-bold flex items-center gap-2"
          >
            <span>Review Selection</span>
            <span className="bg-red-500 text-white text-xs px-2 py-0.5 rounded-full">{selectedFiles.size}</span>
          </button>
        </div>
      )}

      {previewData && (
        <div className="fixed inset-0 bg-black/50 flex items-center justify-center z-50 p-4 backdrop-blur-sm">
          <div className="bg-white rounded-xl shadow-2xl max-w-2xl w-full max-h-[80vh] flex flex-col">
            <div className="p-6 border-b">
              <h3 className="text-xl font-bold text-gray-900 text-red-600">⚠️ Confirm Deletion</h3>
              <p className="text-gray-500 mt-1">You are about to permanently delete <strong className="text-gray-900">{previewData.files.length}</strong> files.</p>
            </div>
            <div className="p-6 overflow-y-auto flex-1 bg-gray-50">
              <ul className="space-y-2">
                {previewData.files.map(f => (
                  <li key={f.id} className="text-sm text-gray-700 flex justify-between bg-white p-2 rounded border border-gray-100 shadow-sm">
                    <span className="truncate flex-1 mr-4 font-mono text-xs" title={f.path}>{f.path}</span>
                    <span className="font-mono text-gray-500 whitespace-nowrap text-xs">{formatSize(f.size)}</span>
                  </li>
                ))}
              </ul>
              <div className="mt-6 pt-4 border-t border-gray-200 flex justify-between items-center">
                <span className="font-medium text-gray-600">Total Space to Free:</span>
                <span className="text-green-600 text-xl font-bold">{formatSize(previewData.total_size)}</span>
              </div>
            </div>
            <div className="p-6 border-t bg-white flex justify-end gap-3 rounded-b-xl">
              <button onClick={() => setPreviewData(null)} className="px-4 py-2 text-gray-600 hover:text-gray-800 font-medium hover:bg-gray-100 rounded transition">Cancel</button>
              <button onClick={handleExecuteCleanup} className="px-6 py-2 bg-red-600 text-white rounded hover:bg-red-700 font-bold shadow-md transition transform active:scale-95">Confirm Delete</button>
            </div>
          </div>
        </div>
      )}
      {lightboxUrl && (
        <div 
          className="fixed inset-0 bg-black/90 flex items-center justify-center z-50 p-4 backdrop-blur-sm cursor-zoom-out"
          onClick={() => setLightboxUrl(null)}
        >
          <img 
            src={lightboxUrl} 
            alt="Full size preview" 
            className="max-w-full max-h-full rounded shadow-2xl"
            onClick={(e) => e.stopPropagation()} // 防止点击图片关闭
          />
          <button 
            className="absolute top-4 right-4 text-white/70 hover:text-white bg-black/50 hover:bg-black/70 rounded-full p-2 transition"
            onClick={() => setLightboxUrl(null)}
          >
            <svg xmlns="http://www.w3.org/2000/svg" className="h-8 w-8" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
      )}
    </div>
  );
}
