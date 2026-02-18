import { useState, useEffect } from 'react';
import DirectoryPicker from './DirectoryPicker';

export default function Folders() {
  const [folders, setFolders] = useState([]);
  const [path, setPath] = useState('');
  const [extensions, setExtensions] = useState('');
  const [exclude, setExclude] = useState('');
  const [error, setError] = useState('');
  const [showPicker, setShowPicker] = useState(false);
  const [editingId, setEditingId] = useState(null);
  const [scanningId, setScanningId] = useState(null); // ID of folder currently being scanned

  const loadFolders = async () => {
    try {
      const res = await fetch('/api/folders');
      const data = await res.json();
      setFolders(data.items || []);
      
      // Check if any folder is scanning
      const scanning = (data.items || []).find(f => f.status === 'scanning');
      if (scanning) {
        setScanningId(scanning.id);
        // Start polling status via useEffect logic
      } else {
        setScanningId(null);
      }
    } catch (err) {
      setError('Failed to load folders');
    }
  };

  useEffect(() => {
    loadFolders();
  }, []); // Run once on mount

  useEffect(() => {
    let interval;
    if (scanningId) {
        interval = setInterval(async () => {
            try {
                const res = await fetch('/api/folders');
                const data = await res.json();
                const items = data.items || [];
                setFolders(items);
                
                const scanning = items.find(f => f.status === 'scanning');
                if (!scanning) {
                    setScanningId(null);
                }
            } catch (err) {}
        }, 1000);
    }
    return () => clearInterval(interval);
  }, [scanningId]);

  const handleScan = async (id) => {
    try {
      const res = await fetch(`/api/scan/start?folder_id=${id}`, { method: 'POST' });
      if (res.ok) {
        setScanningId(id);
        loadFolders(); // refresh immediately
      } else {
        const d = await res.json();
        setError(d.error || 'Start scan failed');
      }
    } catch (err) {
      setError('Network error');
    }
  };

  const handleStop = async () => {
    try {
      await fetch('/api/scan/stop', { method: 'POST' });
      // pollStatus will catch the status change
    } catch (err) {
      setError('Network error');
    }
  };

  const handleSubmit = async (e) => {
    e.preventDefault();
    if (!path) return;
    try {
      const url = editingId ? `/api/folders/${editingId}` : '/api/folders';
      const method = editingId ? 'PUT' : 'POST';
      
      const res = await fetch(url, {
        method,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          path,
          extensions: extensions.split(',').map(s => s.trim()).filter(Boolean),
          exclude_paths: exclude.split(',').map(s => s.trim()).filter(Boolean),
        }),
      });
      if (res.ok) {
        resetForm();
        loadFolders();
      } else {
        const data = await res.json();
        setError(data.error || 'Operation failed');
      }
    } catch (err) {
      setError('Network error');
    }
  };

  const resetForm = () => {
    setPath('');
    setExtensions('');
    setExclude('');
    setEditingId(null);
    setError('');
  };

  const handleEdit = (f) => {
    setPath(f.path);
    setExtensions(f.extensions ? f.extensions.join(', ') : '');
    setExclude(f.exclude_paths ? f.exclude_paths.join(', ') : '');
    setEditingId(f.id);
    setError('');
  };

  const handleDelete = async (id) => {
    if (!confirm('Are you sure?')) return;
    try {
      await fetch(`/api/folders/${id}`, { method: 'DELETE' });
      loadFolders();
    } catch (err) {
      setError('Failed to delete folder');
    }
  };

  return (
    <div>
      <h2 className="text-xl font-bold mb-4 text-gray-700">Manage Folders</h2>
      {error && <div className="p-3 bg-red-100 text-red-700 rounded mb-4">{error}</div>}
      
      {showPicker && (
        <DirectoryPicker 
          onSelect={(p) => {
            setPath(p);
            setShowPicker(false);
          }} 
          onCancel={() => setShowPicker(false)} 
        />
      )}

      <form onSubmit={handleSubmit} className="mb-8 p-6 bg-gray-50 rounded-lg border border-gray-200 relative">
        {editingId && (
            <div className="absolute top-4 right-4 text-xs font-bold text-blue-600 bg-blue-100 px-2 py-1 rounded">
                EDITING MODE
            </div>
        )}
        <div className="grid grid-cols-1 md:grid-cols-3 gap-6 mb-4">
          <div className="col-span-1 md:col-span-3">
            <label className="block text-sm font-medium text-gray-700 mb-1">Folder Path (Absolute)</label>
            <div className="flex gap-2">
                <input 
                type="text" 
                value={path} 
                onChange={e => setPath(e.target.value)} 
                className="flex-1 border border-gray-300 rounded-md px-3 py-2 focus:ring-blue-500 focus:border-blue-500" 
                placeholder="/Users/me/Pictures" 
                required
                />
                <button 
                    type="button" 
                    onClick={() => setShowPicker(true)}
                    className="px-3 py-2 bg-gray-200 text-gray-700 rounded hover:bg-gray-300"
                >
                    Browse...
                </button>
            </div>
            <p className="text-xs text-gray-500 mt-1">Enter the absolute path to the directory you want to scan.</p>
          </div>
          <div>
            <label className="block text-sm font-medium text-gray-700 mb-1">Extensions (Optional)</label>
            <input 
              type="text" 
              value={extensions} 
              onChange={e => setExtensions(e.target.value)} 
              className="w-full border border-gray-300 rounded-md px-3 py-2 focus:ring-blue-500 focus:border-blue-500" 
              placeholder="jpg, png, mp4" 
            />
            <p className="text-xs text-gray-500 mt-1">Comma separated list of file extensions to include.</p>
          </div>
          <div>
            <label className="block text-sm font-medium text-gray-700 mb-1">Exclude Paths (Optional)</label>
            <input 
              type="text" 
              value={exclude} 
              onChange={e => setExclude(e.target.value)} 
              className="w-full border border-gray-300 rounded-md px-3 py-2 focus:ring-blue-500 focus:border-blue-500" 
              placeholder="tmp, .git, node_modules" 
            />
             <p className="text-xs text-gray-500 mt-1">Comma separated list of subdirectories to skip.</p>
          </div>
        </div>
        <div className="flex justify-end gap-3">
            {editingId && (
                <button 
                    type="button" 
                    onClick={resetForm}
                    className="bg-gray-500 text-white px-5 py-2 rounded-md hover:bg-gray-600 transition shadow-sm font-medium"
                >
                    Cancel
                </button>
            )}
            <button type="submit" className="bg-blue-600 text-white px-5 py-2 rounded-md hover:bg-blue-700 transition shadow-sm font-medium">
            {editingId ? 'Update Folder' : 'Add Folder'}
            </button>
        </div>
      </form>

      <div className="overflow-hidden rounded-lg border border-gray-200 shadow-sm">
        <table className="min-w-full bg-white divide-y divide-gray-200">
          <thead className="bg-gray-50">
            <tr>
              <th className="py-3 px-6 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">Path</th>
              <th className="py-3 px-6 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">Extensions</th>
              <th className="py-3 px-6 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">Exclude</th>
              <th className="py-3 px-6 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">Status</th>
              <th className="py-3 px-6 text-right text-xs font-medium text-gray-500 uppercase tracking-wider">Actions</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-gray-200">
            {folders.map(f => (
              <tr key={f.id} className="hover:bg-gray-50 transition">
                <td className="py-4 px-6 text-sm font-mono text-gray-900 break-all">{f.path}</td>
                <td className="py-4 px-6 text-sm text-gray-500">
                  {f.extensions && f.extensions.length > 0 ? (
                      <span className="inline-flex flex-wrap gap-1">
                          {f.extensions.map(ext => (
                              <span key={ext} className="px-2 py-0.5 rounded text-xs bg-blue-100 text-blue-800">{ext}</span>
                          ))}
                      </span>
                  ) : <span className="text-gray-400 italic">All</span>}
                </td>
                <td className="py-4 px-6 text-sm text-gray-500">
                  {f.exclude_paths && f.exclude_paths.length > 0 ? (
                      <span className="inline-flex flex-wrap gap-1">
                          {f.exclude_paths.map(ex => (
                              <span key={ex} className="px-2 py-0.5 rounded text-xs bg-gray-100 text-gray-800">{ex}</span>
                          ))}
                      </span>
                  ) : <span className="text-gray-400 italic">None</span>}
                </td>
                <td className="py-4 px-6 text-sm">
                    {f.status === 'scanning' ? (
                        <div className="flex items-center gap-2">
                             <span className="flex h-2 w-2 relative">
                                <span className="animate-ping absolute inline-flex h-full w-full rounded-full bg-blue-400 opacity-75"></span>
                                <span className="relative inline-flex rounded-full h-2 w-2 bg-blue-500"></span>
                            </span>
                            <span className="text-blue-600 font-medium">Scanning...</span>
                            <span className="text-xs text-gray-400">({f.file_count || 0} files)</span>
                        </div>
                    ) : (
                        <div className="flex flex-col gap-0.5">
                            <span className={`text-xs font-medium uppercase ${f.status === 'error' ? 'text-red-600' : 'text-gray-600'}`}>
                                {f.status || 'IDLE'}
                            </span>
                            {f.scanned_at && (
                                <span className="text-[10px] text-gray-400">
                                    Last: {new Date(f.scanned_at).toLocaleString()}
                                </span>
                            )}
                            {f.file_count > 0 && (
                                <span className="text-[10px] text-gray-400">
                                    {f.file_count} files
                                </span>
                            )}
                        </div>
                    )}
                </td>
                <td className="py-4 px-6 text-right text-sm font-medium flex justify-end gap-2 items-center">
                  {f.status === 'scanning' ? (
                      <button onClick={handleStop} className="text-red-600 hover:text-red-900 bg-red-50 hover:bg-red-100 px-3 py-1 rounded transition border border-red-200">
                        Stop
                      </button>
                  ) : (
                    <>
                      <button 
                        onClick={() => handleScan(f.id)} 
                        disabled={scanningId !== null}
                        className={`px-3 py-1 rounded transition border ${
                            scanningId !== null 
                            ? 'text-gray-400 bg-gray-50 border-gray-200 cursor-not-allowed' 
                            : 'text-green-600 hover:text-green-900 bg-green-50 hover:bg-green-100 border-green-200'
                        }`}
                      >
                        Scan
                      </button>
                      <button onClick={() => handleEdit(f)} disabled={scanningId !== null} className="text-blue-600 hover:text-blue-900 bg-blue-50 hover:bg-blue-100 px-3 py-1 rounded transition">Edit</button>
                      <button onClick={() => handleDelete(f.id)} disabled={scanningId !== null} className="text-red-600 hover:text-red-900 bg-red-50 hover:bg-red-100 px-3 py-1 rounded transition">Delete</button>
                    </>
                  )}
                </td>
              </tr>
            ))}
            {folders.length === 0 && (
              <tr>
                <td colSpan="4" className="py-8 text-center text-gray-500 italic">No folders added yet. Add a folder above to get started.</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
